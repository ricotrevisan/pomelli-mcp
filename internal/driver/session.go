package driver

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
)

type accountContextKey struct{}

// WithAccount returns a derived context that targets the given Google account index
// (0 for /pomelli, N > 0 for /u/N/pomelli), overriding POMELLI_ACCOUNT for that call.
func WithAccount(ctx context.Context, account int) context.Context {
	return context.WithValue(ctx, accountContextKey{}, account)
}

// AccountFromContext returns the per-call account index override from ctx, if present.
func AccountFromContext(ctx context.Context) (int, bool) {
	if ctx == nil {
		return 0, false
	}
	acct, ok := ctx.Value(accountContextKey{}).(int)
	return acct, ok
}

// Config configures the Pomelli CDP driver.
type Config struct {
	CDPURL      string
	DebugDir    string
	AllowAnyURL bool
	Account     int
}

// DefaultConfig loads driver configuration from environment variables.
func DefaultConfig() Config {
	cdp := os.Getenv("POMELLI_CDP_URL")
	if cdp == "" {
		cdp = DefaultCDPURL
	}
	debugDir := os.Getenv("POMELLI_DEBUG_DIR")
	if debugDir == "" {
		if cwd, err := os.Getwd(); err == nil {
			debugDir = filepath.Join(cwd, ".debug")
		} else {
			debugDir = filepath.Join(os.TempDir(), "pomelli-mcp-debug")
		}
	}
	return Config{
		CDPURL:      cdp,
		DebugDir:    debugDir,
		AllowAnyURL: AllowAnyURLFromEnv(),
		Account:     DefaultAccountFromEnv(),
	}
}

// Client manages a single persistent CDP connection and serializes browser operations.
// Keeping one connection open across tool calls preserves Pomelli's dropdowns/modals
// and avoids race conditions across concurrent MCP requests, while tracking one tab
// handle per Google account index so multi-account calls never drive the wrong tab.
type Client struct {
	cfg Config

	mu        sync.Mutex
	cdpCancel context.CancelFunc
	browser   *rod.Browser
	pages     map[int]*rod.Page
}

// New creates a new lazy-connecting Pomelli CDP client.
func New(cfg Config) *Client {
	if cfg.CDPURL == "" {
		cfg.CDPURL = DefaultCDPURL
	}
	if cfg.DebugDir == "" {
		cfg.DebugDir = filepath.Join(os.TempDir(), "pomelli-mcp-debug")
	}
	return &Client{
		cfg:   cfg,
		pages: make(map[int]*rod.Page),
	}
}

func (c *Client) resolveAccount(ctx context.Context) (int, error) {
	if acct, ok := AccountFromContext(ctx); ok {
		if acct < 0 {
			return 0, fmt.Errorf("invalid account index %d: must be >= 0", acct)
		}
		return acct, nil
	}
	if c.cfg.Account < 0 {
		return 0, fmt.Errorf("invalid default account index %d: must be >= 0", c.cfg.Account)
	}
	return c.cfg.Account, nil
}

// Close detaches the CDP client without closing the user's Chrome window.
func (c *Client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.resetLocked()
	return nil
}

func (c *Client) resetLocked() {
	c.pages = make(map[int]*rod.Page)
	c.browser = nil
	if c.cdpCancel != nil {
		// Cancel the CDP context to close our WebSocket and goroutines cleanly
		// WITHOUT sending Browser.close (which would quit the user's browser).
		c.cdpCancel()
		c.cdpCancel = nil
	}
}

func (c *Client) ensureBrowserLocked(ctx context.Context) (*rod.Browser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c.browser != nil {
		return c.browser, nil
	}
	wsURL, err := ResolveCDPWSURL(ctx, c.cfg.CDPURL)
	if err != nil {
		return nil, err
	}
	cdpCtx, cdpCancel := context.WithCancel(context.Background())
	// NoDefaultDevice prevents Rod from altering viewport/UA emulation when attaching to existing tabs.
	b := rod.New().ControlURL(wsURL).NoDefaultDevice().Context(cdpCtx)
	stopWatch := context.AfterFunc(ctx, cdpCancel)
	err = b.Connect()
	if !stopWatch() {
		if err == nil {
			err = ctx.Err()
		}
	}
	if err != nil {
		cdpCancel()
		return nil, fmt.Errorf("connect over CDP (%s): %w", wsURL, err)
	}
	c.cdpCancel = cdpCancel
	c.browser = b
	if c.pages == nil {
		c.pages = make(map[int]*rod.Page)
	}
	return b, nil
}

func isCachedURLAllowedForAccount(rawURL string, account int, allowAny bool) bool {
	if parsed, isPomelli := ParsePomelliURL(rawURL); isPomelli {
		if parsed.Account != account {
			// Tab was navigated to a different Pomelli account; never drive it for this account.
			return false
		}
		if parsed.IsAbout {
			// Re-scan targets in case a logged-in tab for this account now exists.
			return false
		}
		return true
	}
	if allowAny {
		return true
	}
	// Keep cached tab only if it is on Google's sign-in flow so Status can report needs_login;
	// evict unrelated sites (e.g. if the user navigated the tab elsewhere).
	if u, err := url.Parse(rawURL); err == nil && strings.EqualFold(u.Hostname(), "accounts.google.com") {
		return true
	}
	return false
}

const healthCheckTimeout = 3 * time.Second

func evalPageHref(ctx context.Context, pg *rod.Page) (string, error) {
	healthCtx, cancel := context.WithTimeout(ctx, healthCheckTimeout)
	defer cancel()
	v, err := pg.Context(healthCtx).Eval(`() => location.href`)
	if err != nil {
		return "", err
	}
	return v.Value.Str(), nil
}

func (c *Client) pageHealthyForAccountLocked(ctx context.Context, account int) (*rod.Page, bool) {
	if c.browser == nil {
		return nil, false
	}
	pg, ok := c.pages[account]
	if !ok || pg == nil {
		return nil, false
	}
	// Run a short-timeout session-level eval bounded by ctx so detached sessions,
	// canceled contexts, and blocking JS dialogs cannot stall or poison later calls.
	href, err := evalPageHref(ctx, pg)
	if err != nil {
		delete(c.pages, account)
		return nil, false
	}
	if !isCachedURLAllowedForAccount(href, account, c.cfg.AllowAnyURL) {
		delete(c.pages, account)
		return nil, false
	}
	return pg, true
}

func listPageTargets(ctx context.Context, b *rod.Browser) ([]*proto.TargetTargetInfo, error) {
	res, err := (proto.TargetGetTargets{}).Call(b.Context(ctx))
	if err != nil {
		return nil, err
	}
	targets := make([]*proto.TargetTargetInfo, 0, len(res.TargetInfos))
	for _, info := range res.TargetInfos {
		if info.Type == proto.TargetTargetInfoTypePage {
			targets = append(targets, info)
		}
	}
	return targets, nil
}

func (c *Client) ensurePageLocked(ctx context.Context, account int) (*rod.Page, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if pg, ok := c.pageHealthyForAccountLocked(ctx, account); ok {
		setupCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		_, _ = pg.Context(setupCtx).Activate()
		cancel()
		return pg, nil
	}

	attachTarget := func() (*rod.Page, bool, error) {
		b, err := c.ensureBrowserLocked(ctx)
		if err != nil {
			return nil, false, err
		}

		// Discover tabs via CDP Target.getTargets metadata BEFORE attaching so we never
		// attach a CDP session to (or mutate emulation on) another account's tab.
		targets, err := listPageTargets(ctx, b)
		if err != nil {
			if ctx.Err() != nil {
				return nil, false, ctx.Err()
			}
			return nil, true, fmt.Errorf("list Chrome targets: %w", err)
		}

		urls := make([]string, len(targets))
		for i, t := range targets {
			urls[i] = t.URL
		}

		if idx := SelectTabForAccount(urls, account); idx >= 0 {
			pg, err := b.PageFromTarget(targets[idx].TargetID)
			if err != nil {
				return nil, ctx.Err() == nil, fmt.Errorf("attach to Pomelli tab for account %d: %w", account, err)
			}
			// Revalidate live URL & session attachment immediately after attach (before
			// Activate or caching) to catch both detached Rod target handles and races where
			// the tab switched accounts between Target.getTargets and attach.
			href, err := evalPageHref(ctx, pg)
			if err != nil {
				return nil, ctx.Err() == nil, fmt.Errorf("verify attached tab session for account %d: %w", account, err)
			}
			if parsed, ok := ParsePomelliURL(href); ok && parsed.Account != account {
				return nil, false, fmt.Errorf("requested account %d but attached tab moved to account %d (%s)", account, parsed.Account, href)
			}
			if !isCachedURLAllowedForAccount(href, account, c.cfg.AllowAnyURL) && !IsPomelliAboutURL(href) {
				return nil, false, fmt.Errorf("requested account %d but attached tab moved to unexpected URL %q", account, href)
			}
			return pg, false, nil
		}

		pg, err := b.Page(proto.TargetCreateTarget{URL: PomelliURL(account, "")})
		if err != nil {
			return nil, ctx.Err() == nil, fmt.Errorf("open Pomelli tab for account %d: %w", account, err)
		}
		_ = pg.Context(ctx).WaitLoad()
		waitForHydration(ctx, pg.Context(ctx), 5*time.Second)

		// Verify Google did not redirect the newly opened tab onto a different Pomelli account.
		if err := assertPageAccount(pg.Context(ctx), account); err != nil {
			_ = pg.Close()
			return nil, false, err
		}
		return pg, false, nil
	}

	target, retryable, err := attachTarget()
	if err != nil && retryable && ctx.Err() == nil {
		// Reconnect browser once to clear stale CDP connections or Rod's detached target cache.
		c.resetLocked()
		target, _, err = attachTarget()
	}
	if err != nil {
		return nil, err
	}

	setupCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, _ = target.Context(setupCtx).Activate()
	// Always intercept native OS file chooser dialogs at the CDP level so an
	// accidental click on an upload button can never deadlock Chrome/CDP.
	_ = proto.PageSetInterceptFileChooserDialog{Enabled: true}.Call(target.Context(setupCtx))

	c.pages[account] = target
	return target, nil
}

func (c *Client) withAccountPage(ctx context.Context, account int, fn func(p *rod.Page) error) error {
	if account < 0 {
		return fmt.Errorf("invalid account index %d: must be >= 0", account)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}

	page, err := c.ensurePageLocked(ctx, account)
	if err != nil {
		return err
	}
	if err := fn(page.Context(ctx)); err != nil {
		if ctx.Err() == nil {
			if _, ok := c.pageHealthyForAccountLocked(ctx, account); !ok {
				delete(c.pages, account)
			}
		} else {
			// Drop cached handle after cancellation so an interrupted session cannot poison later calls.
			delete(c.pages, account)
		}
		return err
	}
	return nil
}

func (c *Client) withPage(ctx context.Context, fn func(p *rod.Page) error) error {
	account, err := c.resolveAccount(ctx)
	if err != nil {
		return err
	}
	return c.withAccountPage(ctx, account, fn)
}
