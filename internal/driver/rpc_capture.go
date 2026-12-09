package driver

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
)

const (
	labsSageHost       = "labssage-pa.clients6.google.com"
	labsSagePathPrefix = "/$rpc/google.internal.labs.sage.v1.LabsSageService/"
)

// CapturedRPC represents one passively observed LabsSageService HTTP response over CDP.
// Request headers, cookies, SAPISIDHASH, and API keys are never captured or persisted.
type CapturedRPC struct {
	Method    string          `json:"method"`
	Status    int             `json:"status"`
	Timestamp string          `json:"timestamp"`
	Body      json.RawMessage `json:"body,omitempty"`
	Error     string          `json:"error,omitempty"`
}

// RPCCaptureOptions configures passive CDP LabsSageService capture.
type RPCCaptureOptions struct {
	URL     string
	Reload  bool
	Settle  time.Duration
	OutFile string
	Redact  bool
}

// RPCCaptureResult is returned by CaptureLabsSageRPCs.
type RPCCaptureResult struct {
	Account      int           `json:"account"`
	AccountEmail string        `json:"account_email,omitempty"`
	URL          string        `json:"url"`
	Count        int           `json:"count"`
	Methods      []string      `json:"methods"`
	Calls        []CapturedRPC `json:"calls"`
	OutFile      string        `json:"out_file,omitempty"`
}

// ExtractLabsSageMethod extracts the RPC method name if rawURL targets LabsSageService.
func ExtractLabsSageMethod(rawURL string) (string, bool) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", false
	}
	if !strings.EqualFold(u.Hostname(), labsSageHost) {
		return "", false
	}
	if !strings.HasPrefix(u.Path, labsSagePathPrefix) {
		return "", false
	}
	method := strings.TrimSpace(strings.TrimPrefix(u.Path, labsSagePathPrefix))
	if idx := strings.IndexByte(method, '/'); idx >= 0 {
		method = method[:idx]
	}
	if method == "" {
		return "", false
	}
	return method, true
}

// NormalizeRPCResponseBody decodes CDP base64 encoding, strips Google XSSI prefixes
// (`)]}'`), and decodes `X-Goog-Encode-Response-If-Executable: base64` payloads when needed.
func NormalizeRPCResponseBody(body string, base64Encoded bool) (json.RawMessage, error) {
	raw := []byte(body)
	if base64Encoded {
		decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(body))
		if err != nil {
			return nil, fmt.Errorf("decode cdp base64 body: %w", err)
		}
		raw = decoded
	}

	raw = stripXSSI(raw)
	if json.Valid(raw) {
		return json.RawMessage(raw), nil
	}

	// Google's `X-Goog-Encode-Response-If-Executable: base64` returns a raw base64 body
	// whose decoded bytes are the JSON+protobuf array.
	trimmed := strings.TrimSpace(string(raw))
	if trimmed != "" && trimmed[0] != '[' && trimmed[0] != '{' {
		for _, enc := range []*base64.Encoding{
			base64.StdEncoding,
			base64.RawStdEncoding,
			base64.URLEncoding,
			base64.RawURLEncoding,
		} {
			if decoded, err := enc.DecodeString(trimmed); err == nil {
				candidate := stripXSSI(decoded)
				if json.Valid(candidate) {
					return json.RawMessage(candidate), nil
				}
			}
		}
	}

	return nil, fmt.Errorf("response body is not valid JSON (%d bytes)", len(raw))
}

func stripXSSI(b []byte) []byte {
	b = bytes.TrimSpace(b)
	for _, prefix := range [][]byte{
		[]byte(")]}'\n"),
		[]byte(")]}'\r\n"),
		[]byte(")]}'"),
	} {
		if bytes.HasPrefix(b, prefix) {
			return bytes.TrimSpace(b[len(prefix):])
		}
	}
	return b
}

var (
	redactEmailRe  = regexp.MustCompile(`[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}`)
	redactDomainRe = regexp.MustCompile(`https?://(?:www\.)?([a-zA-Z0-9\-]+\.[a-zA-Z]{2,})(/[^\s"']*)?`)
)

// RedactCapturedRPCs removes emails and non-Google website URLs while preserving
// JSON structure, array indices, and labs.google.com resource URLs for test fixtures.
func RedactCapturedRPCs(calls []CapturedRPC) []CapturedRPC {
	out := make([]CapturedRPC, len(calls))
	for i, c := range calls {
		cp := c
		if len(c.Body) > 0 {
			s := string(c.Body)
			s = redactEmailRe.ReplaceAllString(s, "user@example.test")
			s = redactDomainRe.ReplaceAllStringFunc(s, func(match string) string {
				u, err := url.Parse(match)
				if err != nil {
					return match
				}
				host := strings.ToLower(u.Hostname())
				if strings.HasSuffix(host, ".google.com") ||
					strings.HasSuffix(host, ".googleusercontent.com") ||
					strings.HasSuffix(host, ".gstatic.com") ||
					strings.HasSuffix(host, ".googleapis.com") {
					return match
				}
				return "https://example.test" + u.Path
			})
			cp.Body = json.RawMessage(s)
		}
		out[i] = cp
	}
	return out
}

type trackedRPC struct {
	reqID     proto.NetworkRequestID
	method    string
	status    int
	timestamp string
	fetched   bool
	evicted   bool
	canceled  bool
	body      json.RawMessage
	errStr    string
}

func captureLabsSageOnPage(ctx context.Context, p *rod.Page, targetURL string, reload bool, settle time.Duration) ([]CapturedRPC, error) {
	if settle <= 0 {
		settle = 3 * time.Second
	}
	if err := (proto.NetworkEnable{}).Call(p); err != nil {
		return nil, fmt.Errorf("enable CDP network domain: %w", err)
	}
	defer func() {
		_ = (proto.NetworkDisable{}).Call(p)
	}()

	var (
		mu         sync.Mutex
		order      []proto.NetworkRequestID
		tracked    = make(map[proto.NetworkRequestID]*trackedRPC)
		reqMethods = make(map[proto.NetworkRequestID]string)
		wg         sync.WaitGroup
		closed     bool
	)

	fetchBody := func(rec *trackedRPC) {
		mu.Lock()
		if rec.fetched || rec.canceled {
			mu.Unlock()
			return
		}
		rec.fetched = true
		reqID := rec.reqID
		mu.Unlock()

		fCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		resp, err := (proto.NetworkGetResponseBody{RequestID: reqID}).Call(p.Context(fCtx))
		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			// Chrome evicts response bodies for CORS preflights, canceled XHRs, and
			// pre-redirect documents (e.g. /pomelli/campaigns -> /u/0/pomelli/campaigns).
			if strings.Contains(err.Error(), "No resource with given identifier found") {
				rec.evicted = true
				return
			}
			rec.errStr = err.Error()
			return
		}
		norm, err := NormalizeRPCResponseBody(resp.Body, resp.Base64Encoded)
		if err != nil {
			rec.errStr = err.Error()
			return
		}
		rec.body = norm
	}

	// Only accept responses received after navigation/reload begins so stale XHRs from the
	// previous document do not produce CDP "-32000 No resource with given identifier found".
	accepting := targetURL == "" && !reload
	evCtx, cancelEv := context.WithCancel(ctx)
	waitEvents := p.Context(evCtx).EachEvent(
		func(e *proto.NetworkRequestWillBeSent) {
			if e == nil || e.Request == nil {
				return
			}
			mu.Lock()
			if !closed {
				reqMethods[e.RequestID] = e.Request.Method
			}
			mu.Unlock()
		},
		func(e *proto.NetworkResponseReceived) {
			if e == nil || e.Response == nil {
				return
			}
			// Ignore CORS preflights (OPTIONS) which have no response body.
			if e.Type == proto.NetworkResourceTypePreflight {
				return
			}
			mu.Lock()
			okAccept := accepting && !closed
			httpMethod := reqMethods[e.RequestID]
			mu.Unlock()
			if !okAccept {
				return
			}
			if httpMethod != "" && !strings.EqualFold(httpMethod, "POST") {
				return
			}
			method, ok := ExtractLabsSageMethod(e.Response.URL)
			if !ok {
				return
			}
			mu.Lock()
			if !closed {
				if _, exists := tracked[e.RequestID]; !exists {
					order = append(order, e.RequestID)
					tracked[e.RequestID] = &trackedRPC{
						reqID:     e.RequestID,
						method:    method,
						status:    e.Response.Status,
						timestamp: time.Now().UTC().Format(time.RFC3339Nano),
					}
				}
			}
			mu.Unlock()
		},
		func(e *proto.NetworkLoadingFailed) {
			if e == nil {
				return
			}
			mu.Lock()
			if rec, ok := tracked[e.RequestID]; ok {
				rec.canceled = true
			}
			mu.Unlock()
		},
		func(e *proto.NetworkLoadingFinished) {
			if e == nil {
				return
			}
			mu.Lock()
			if closed {
				mu.Unlock()
				return
			}
			rec, ok := tracked[e.RequestID]
			if !ok || rec.canceled {
				mu.Unlock()
				return
			}
			wg.Add(1)
			mu.Unlock()
			go func() {
				defer wg.Done()
				fetchBody(rec)
			}()
		},
	)
	evDone := make(chan struct{})
	go func() {
		defer close(evDone)
		waitEvents()
	}()

	stopEvents := func() {
		mu.Lock()
		closed = true
		mu.Unlock()
		cancelEv()
		select {
		case <-evDone:
		case <-time.After(2 * time.Second):
		}
	}

	curURL, _, _ := pageURLAndTitle(p)
	if targetURL != "" {
		mu.Lock()
		accepting = true
		mu.Unlock()
		if strings.TrimRight(curURL, "/") == strings.TrimRight(targetURL, "/") && reload {
			if err := p.Reload(); err != nil {
				stopEvents()
				return nil, fmt.Errorf("reload %s: %w", targetURL, err)
			}
		} else {
			if err := p.Navigate(targetURL); err != nil {
				stopEvents()
				return nil, fmt.Errorf("navigate to %s: %w", targetURL, err)
			}
		}
		_ = p.WaitLoad()
		waitForHydration(ctx, p, 8*time.Second)
	} else if reload {
		mu.Lock()
		accepting = true
		mu.Unlock()
		if err := p.Reload(); err != nil {
			stopEvents()
			return nil, fmt.Errorf("reload page: %w", err)
		}
		_ = p.WaitLoad()
		waitForHydration(ctx, p, 8*time.Second)
	}

	if err := sleepCtx(ctx, settle); err != nil {
		stopEvents()
		return nil, err
	}

	stopEvents()

	// Drain any tracked requests whose LoadingFinished fired late or raced.
	mu.Lock()
	pending := make([]*trackedRPC, 0, len(order))
	for _, id := range order {
		if rec := tracked[id]; rec != nil && !rec.fetched {
			pending = append(pending, rec)
		}
	}
	mu.Unlock()
	for _, rec := range pending {
		fetchBody(rec)
	}

	doneCh := make(chan struct{})
	go func() {
		wg.Wait()
		close(doneCh)
	}()
	select {
	case <-doneCh:
	case <-time.After(5 * time.Second):
	case <-ctx.Done():
	}

	mu.Lock()
	defer mu.Unlock()
	calls := make([]CapturedRPC, 0, len(order))
	for _, id := range order {
		rec := tracked[id]
		if rec == nil || rec.canceled || rec.evicted {
			continue
		}
		calls = append(calls, CapturedRPC{
			Method:    rec.method,
			Status:    rec.status,
			Timestamp: rec.timestamp,
			Body:      rec.body,
			Error:     rec.errStr,
		})
	}
	return calls, nil
}

// CaptureLabsSageRPCs passively observes LabsSageService responses during a page load/reload
// without forging headers or replaying requests.
func (c *Client) CaptureLabsSageRPCs(ctx context.Context, opts RPCCaptureOptions) (RPCCaptureResult, error) {
	targetAccount, err := c.resolveAccount(ctx)
	if err != nil {
		return RPCCaptureResult{}, err
	}
	targetURL := strings.TrimSpace(opts.URL)
	if targetURL != "" {
		safeURL, err := ValidatePomelliURL(targetURL, c.cfg.AllowAnyURL)
		if err != nil {
			return RPCCaptureResult{}, err
		}
		explicitAcct, hasExplicit := AccountFromContext(ctx)
		targetAccount, targetURL, err = ResolveGotoTarget(safeURL, c.cfg.Account, explicitAcct, hasExplicit)
		if err != nil {
			return RPCCaptureResult{}, err
		}
	}

	var res RPCCaptureResult
	err = c.withAccountPage(ctx, targetAccount, func(p *rod.Page) error {
		calls, err := captureLabsSageOnPage(ctx, p, targetURL, opts.Reload, opts.Settle)
		if err != nil {
			return err
		}
		if opts.Redact {
			calls = RedactCapturedRPCs(calls)
		}
		u, _, err := pageURLAndTitle(p)
		if err != nil {
			return err
		}
		methodSet := make(map[string]bool)
		for _, call := range calls {
			methodSet[call.Method] = true
		}
		methods := make([]string, 0, len(methodSet))
		for m := range methodSet {
			methods = append(methods, m)
		}
		sort.Strings(methods)

		email := pageAccountEmail(p)
		if opts.Redact && email != "" {
			email = "user@example.test"
		}
		res = RPCCaptureResult{
			Account:      targetAccount,
			AccountEmail: email,
			URL:          u,
			Count:        len(calls),
			Methods:      methods,
			Calls:        calls,
		}
		return nil
	})
	if err != nil {
		return RPCCaptureResult{}, err
	}

	if outFile := strings.TrimSpace(opts.OutFile); outFile != "" {
		if err := os.MkdirAll(filepath.Dir(outFile), 0o755); err != nil {
			return RPCCaptureResult{}, fmt.Errorf("create output dir for %s: %w", outFile, err)
		}
		data, err := json.MarshalIndent(res, "", "  ")
		if err != nil {
			return RPCCaptureResult{}, err
		}
		if err := os.WriteFile(outFile, data, 0o600); err != nil {
			return RPCCaptureResult{}, fmt.Errorf("write capture fixture %s: %w", outFile, err)
		}
		res.OutFile = outFile
	}
	return res, nil
}
