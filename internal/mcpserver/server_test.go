package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/ricotrevisan/pomelli-mcp/internal/driver"
)

type fakeDriver struct {
	lastAccount    int
	lastHasAccount bool
}

func (f *fakeDriver) record(ctx context.Context) int {
	acct, ok := driver.AccountFromContext(ctx)
	f.lastAccount = acct
	f.lastHasAccount = ok
	return acct
}

func (f *fakeDriver) Status(ctx context.Context) (driver.StatusResult, error) {
	acct := f.record(ctx)
	return driver.StatusResult{
		Account:      acct,
		URL:          driver.PomelliURL(acct, "onboarding"),
		Title:        "Pomelli",
		OnPomelli:    true,
		Ready:        true,
		ProfileState: driver.ProfileStateOnboarding,
		InOnboarding: true,
	}, nil
}

func (f *fakeDriver) Snapshot(ctx context.Context) (driver.SnapshotResult, error) {
	acct := f.record(ctx)
	return driver.SnapshotResult{URL: driver.PomelliURL(acct, "onboarding"), Title: "Pomelli"}, nil
}

func (f *fakeDriver) Goto(ctx context.Context, rawURL string) (driver.GotoResult, error) {
	f.record(ctx)
	safe, err := driver.ValidatePomelliURL(rawURL, false)
	if err != nil {
		return driver.GotoResult{}, err
	}
	return driver.GotoResult{URL: safe}, nil
}

func (f *fakeDriver) ClickText(ctx context.Context, text string) (driver.ClickResult, error) {
	return f.ClickTextWithOptions(ctx, text, driver.ClickOptions{Index: -1})
}

func (f *fakeDriver) ClickTextWithOptions(ctx context.Context, text string, opts driver.ClickOptions) (driver.ClickResult, error) {
	f.record(ctx)
	idx := opts.Index
	if idx < 0 {
		idx = 0
	}
	return driver.ClickResult{Clicked: text, Matches: 1, Index: idx, Via: "interactive-text"}, nil
}

func (f *fakeDriver) UploadVia(ctx context.Context, clickTarget, filePath string) (driver.UploadResult, error) {
	f.record(ctx)
	if strings.Contains(filePath, "missing") {
		return driver.UploadResult{}, errors.New("upload file not found: " + filePath)
	}
	return driver.UploadResult{Uploaded: filePath, Via: clickTarget}, nil
}

func (f *fakeDriver) FillFirstInput(ctx context.Context, value, _ string) (driver.FillResult, error) {
	f.record(ctx)
	return driver.FillResult{Filled: value, Mode: "native-setter"}, nil
}

func (f *fakeDriver) PressKey(ctx context.Context, keySpec string) (driver.PressResult, error) {
	f.record(ctx)
	return driver.PressResult{Pressed: keySpec}, nil
}

func (f *fakeDriver) ExtractDNA(ctx context.Context, businessURL string) (driver.DNAResult, error) {
	f.record(ctx)
	return driver.DNAResult{Done: true, URL: businessURL}, nil
}

func (f *fakeDriver) CreateCampaign(ctx context.Context, brief, _ string) (driver.CampaignResult, error) {
	acct := f.record(ctx)
	return driver.CampaignResult{OK: true, CampaignID: "1", CampaignReached: true, Idle: true, URL: driver.PomelliURL(acct, "campaigns/1"), Body: brief}, nil
}

func (f *fakeDriver) GetCampaign(ctx context.Context, opts driver.GetCampaignOptions) (driver.CampaignPacket, error) {
	acct := f.record(ctx)
	src := "rpc"
	if opts.DisableRPC {
		src = "dom"
	}
	return driver.CampaignPacket{
		Source:      src,
		Account:     acct,
		CampaignID:  "camp_1",
		CampaignURL: driver.PomelliURL(acct, "campaigns/camp_1"),
		State:       "ready",
		Creatives:   []driver.CampaignCreative{},
	}, nil
}

func (f *fakeDriver) CreatePhotoshoot(ctx context.Context, opts driver.PhotoshootOptions) (driver.PhotoshootResult, error) {
	acct := f.record(ctx)
	return driver.PhotoshootResult{OK: true, Mode: "prompt", AspectRatio: opts.AspectRatio, URL: driver.PomelliURL(acct, "photoshoot")}, nil
}

func (f *fakeDriver) CreateBrandBook(ctx context.Context, _ driver.BrandBookOptions) (driver.BrandBookResult, error) {
	acct := f.record(ctx)
	return driver.BrandBookResult{OK: true, URL: driver.PomelliURL(acct, "brand-book")}, nil
}

func (f *fakeDriver) WaitIdle(ctx context.Context, _ time.Duration) (driver.WaitResult, error) {
	f.record(ctx)
	return driver.WaitResult{Idle: true}, nil
}

func (f *fakeDriver) ReadPage(ctx context.Context) (driver.ReadPageResult, error) {
	acct := f.record(ctx)
	return driver.ReadPageResult{URL: driver.PomelliURL(acct, "onboarding"), Body: "hello"}, nil
}

func (f *fakeDriver) DownloadImages(ctx context.Context, outDir string, minPx int) (driver.DownloadResult, error) {
	return f.DownloadAssets(ctx, driver.DownloadOptions{OutDir: outDir, MinPx: minPx})
}

func (f *fakeDriver) DownloadAssets(ctx context.Context, opts driver.DownloadOptions) (driver.DownloadResult, error) {
	f.record(ctx)
	src := "rpc"
	if opts.DisableRPC {
		src = "dom"
	}
	return driver.DownloadResult{Count: 0, Source: src, Files: []string{}, Errors: []string{}}, nil
}

func (f *fakeDriver) EvalJS(ctx context.Context, expr string) (driver.JSResult, error) {
	f.record(ctx)
	return driver.JSResult{Result: expr}, nil
}

func assertAccountSchemaOptionalInteger(t *testing.T, tool *mcp.Tool) {
	t.Helper()
	rawSchema, err := json.Marshal(tool.InputSchema)
	if err != nil {
		t.Fatalf("marshal schema for %s: %v", tool.Name, err)
	}
	var schema struct {
		Properties map[string]struct {
			Type any `json:"type"`
		} `json:"properties"`
		Required []string `json:"required"`
	}
	if err := json.Unmarshal(rawSchema, &schema); err != nil {
		t.Fatalf("unmarshal schema for %s: %v", tool.Name, err)
	}
	prop, ok := schema.Properties["account"]
	if !ok {
		t.Fatalf("tool %s missing 'account' property: %s", tool.Name, string(rawSchema))
	}
	// Go MCP SDK encodes *int as "integer" or ["null", "integer"].
	typeJSON, _ := json.Marshal(prop.Type)
	if !strings.Contains(string(typeJSON), "integer") {
		t.Errorf("tool %s 'account' property must be integer, got %s", tool.Name, string(typeJSON))
	}
	for _, req := range schema.Required {
		if req == "account" {
			t.Errorf("tool %s 'account' property must be optional, but appears in required: %v", tool.Name, schema.Required)
		}
	}
}

func connectInMemory(t *testing.T, drv *fakeDriver, opts Options) (*mcp.ClientSession, func()) {
	t.Helper()
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	srv := New(drv, opts)
	ss, err := srv.Connect(ctx, st, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	cli := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	cs, err := cli.Connect(ctx, ct, nil)
	if err != nil {
		_ = ss.Close()
		t.Fatalf("client connect: %v", err)
	}
	return cs, func() {
		_ = cs.Close()
		_ = ss.Close()
	}
}

func TestServerToolListAndSecurityGates(t *testing.T) {
	ctx := context.Background()
	drv := &fakeDriver{}
	cs, cleanup := connectInMemory(t, drv, Options{EnableUnsafeJS: false})
	defer cleanup()

	list, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	names := make(map[string]bool)
	for _, tool := range list.Tools {
		names[tool.Name] = true
		assertAccountSchemaOptionalInteger(t, tool)
	}
	if !names["pomelli_upload"] || !names["pomelli_photoshoot"] || !names["pomelli_brand_book"] || !names["pomelli_get_campaign"] {
		t.Errorf("expected pomelli_upload, pomelli_photoshoot, pomelli_brand_book, and pomelli_get_campaign tools to be registered: %v", names)
	}
	if names["pomelli_js"] {
		t.Errorf("expected pomelli_js to be disabled by default")
	}

	for _, blocked := range []string{
		"https://mail.google.com",
		"https://labs.google.com.evil.com/pomelli",
		"https://labs.google.com/u/x/pomelli",
		"https://labs.google.com/u/01/pomelli",
	} {
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{
			Name:      "pomelli_goto",
			Arguments: map[string]any{"url": blocked},
		})
		if err != nil {
			t.Fatalf("CallTool transport error: %v", err)
		}
		if !res.IsError {
			t.Fatalf("expected IsError=true for blocked URL %q, got %+v", blocked, res)
		}
		if len(res.Content) == 0 {
			t.Fatalf("expected error message content")
		}
		if tc, ok := res.Content[0].(*mcp.TextContent); !ok || !strings.Contains(tc.Text, "refusing to navigate") {
			t.Fatalf("unexpected error text for %q: %+v", blocked, res.Content[0])
		}
	}

	// Verify account overrides reach navigation and high-level workflow tools.
	workflowCalls := []struct {
		name string
		args map[string]any
		want int
	}{
		{"pomelli_goto", map[string]any{"url": "https://labs.google.com/u/1/pomelli/onboarding", "account": 1}, 1},
		{"pomelli_extract_dna", map[string]any{"business_url": "https://example.com", "account": 1}, 1},
		{"pomelli_create_campaign", map[string]any{"brief": "Launch", "account": 2}, 2},
		{"pomelli_get_campaign", map[string]any{"campaign_url": "https://labs.google.com/u/1/pomelli/campaigns/abc", "account": 1}, 1},
		{"pomelli_download_assets", map[string]any{"out_dir": "/tmp/out", "account": 1}, 1},
		{"pomelli_photoshoot", map[string]any{"prompt": "Studio", "account": 1}, 1},
		{"pomelli_brand_book", map[string]any{"cover_index": 0, "account": 2}, 2},
		{"pomelli_status", map[string]any{"account": 0}, 0},
	}
	for _, wc := range workflowCalls {
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: wc.name, Arguments: wc.args})
		if err != nil || res.IsError {
			t.Fatalf("%s failed: err=%v res=%+v", wc.name, err, res)
		}
		if !drv.lastHasAccount || drv.lastAccount != wc.want {
			t.Errorf("%s: expected account=%d forwarded via context, got has=%v acct=%d", wc.name, wc.want, drv.lastHasAccount, drv.lastAccount)
		}
	}

	// Verify omitted account leaves AccountFromContext false.
	statusRes, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "pomelli_status"})
	if err != nil || statusRes.IsError {
		t.Fatalf("pomelli_status failed: err=%v res=%+v", err, statusRes)
	}
	if drv.lastHasAccount {
		t.Errorf("expected omitted account not to set explicit account in context")
	}
}

func TestServerUnsafeJSOptIn(t *testing.T) {
	ctx := context.Background()
	drv := &fakeDriver{}
	cs, cleanup := connectInMemory(t, drv, Options{EnableUnsafeJS: true})
	defer cleanup()

	list, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	found := false
	for _, tool := range list.Tools {
		if tool.Name == "pomelli_js" {
			found = true
			assertAccountSchemaOptionalInteger(t, tool)
		}
	}
	if !found {
		t.Fatalf("expected pomelli_js when EnableUnsafeJS=true")
	}
}
