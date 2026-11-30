package mcpserver

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/ricotrevisan/pomelli-mcp/internal/driver"
)

type fakeDriver struct{}

func (fakeDriver) Status(context.Context) (driver.StatusResult, error) {
	return driver.StatusResult{
		URL:       "https://labs.google.com/pomelli/onboarding",
		Title:     "Pomelli",
		OnPomelli: true,
		Ready:     true,
	}, nil
}

func (fakeDriver) Snapshot(context.Context) (driver.SnapshotResult, error) {
	return driver.SnapshotResult{URL: "https://labs.google.com/pomelli/onboarding", Title: "Pomelli"}, nil
}

func (fakeDriver) Goto(_ context.Context, rawURL string) (driver.GotoResult, error) {
	safe, err := driver.ValidatePomelliURL(rawURL, false)
	if err != nil {
		return driver.GotoResult{}, err
	}
	return driver.GotoResult{URL: safe}, nil
}

func (fakeDriver) ClickText(_ context.Context, text string) (driver.ClickResult, error) {
	return driver.ClickResult{Clicked: text, Matches: 1, Via: "interactive-text"}, nil
}

func (fakeDriver) UploadVia(_ context.Context, clickTarget, filePath string) (driver.UploadResult, error) {
	if strings.Contains(filePath, "missing") {
		return driver.UploadResult{}, errors.New("upload file not found: " + filePath)
	}
	return driver.UploadResult{Uploaded: filePath, Via: clickTarget}, nil
}

func (fakeDriver) FillFirstInput(_ context.Context, value, _ string) (driver.FillResult, error) {
	return driver.FillResult{Filled: value, Mode: "native-setter"}, nil
}

func (fakeDriver) PressKey(_ context.Context, keySpec string) (driver.PressResult, error) {
	return driver.PressResult{Pressed: keySpec}, nil
}

func (fakeDriver) ExtractDNA(_ context.Context, businessURL string) (driver.DNAResult, error) {
	return driver.DNAResult{Done: true, URL: businessURL}, nil
}

func (fakeDriver) CreateCampaign(_ context.Context, brief, _ string) (driver.CampaignResult, error) {
	return driver.CampaignResult{OK: true, CampaignReached: true, URL: "https://labs.google.com/pomelli/campaigns/1", Body: brief}, nil
}

func (fakeDriver) CreatePhotoshoot(_ context.Context, opts driver.PhotoshootOptions) (driver.PhotoshootResult, error) {
	return driver.PhotoshootResult{OK: true, Mode: "prompt", AspectRatio: opts.AspectRatio, URL: driver.PhotoshootURL}, nil
}

func (fakeDriver) CreateBrandBook(_ context.Context, _ driver.BrandBookOptions) (driver.BrandBookResult, error) {
	return driver.BrandBookResult{OK: true, URL: driver.BrandBookURL}, nil
}

func (fakeDriver) WaitIdle(_ context.Context, _ time.Duration) (driver.WaitResult, error) {
	return driver.WaitResult{Idle: true}, nil
}

func (fakeDriver) ReadPage(context.Context) (driver.ReadPageResult, error) {
	return driver.ReadPageResult{URL: "https://labs.google.com/pomelli/onboarding", Body: "hello"}, nil
}

func (fakeDriver) DownloadImages(_ context.Context, _ string, _ int) (driver.DownloadResult, error) {
	return driver.DownloadResult{Count: 0, Files: []string{}, Errors: []string{}}, nil
}

func (fakeDriver) EvalJS(_ context.Context, expr string) (driver.JSResult, error) {
	return driver.JSResult{Result: expr}, nil
}

func connectInMemory(t *testing.T, opts Options) (*mcp.ClientSession, func()) {
	t.Helper()
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	srv := New(fakeDriver{}, opts)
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
	cs, cleanup := connectInMemory(t, Options{EnableUnsafeJS: false})
	defer cleanup()

	list, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	names := make(map[string]bool)
	for _, tool := range list.Tools {
		names[tool.Name] = true
	}
	if !names["pomelli_upload"] || !names["pomelli_photoshoot"] || !names["pomelli_brand_book"] {
		t.Errorf("expected pomelli_upload, pomelli_photoshoot, and pomelli_brand_book tools to be registered: %v", names)
	}
	if names["pomelli_js"] {
		t.Errorf("expected pomelli_js to be disabled by default")
	}

	res, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "pomelli_goto",
		Arguments: map[string]any{"url": "https://mail.google.com"},
	})
	if err != nil {
		t.Fatalf("CallTool transport error: %v", err)
	}
	if !res.IsError {
		t.Fatalf("expected IsError=true for blocked URL, got %+v", res)
	}
	if len(res.Content) == 0 {
		t.Fatalf("expected error message content")
	}
	if tc, ok := res.Content[0].(*mcp.TextContent); !ok || !strings.Contains(tc.Text, "refusing to navigate") {
		t.Fatalf("unexpected error text: %+v", res.Content[0])
	}

	statusRes, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "pomelli_status"})
	if err != nil || statusRes.IsError {
		t.Fatalf("pomelli_status failed: err=%v res=%+v", err, statusRes)
	}
}

func TestServerUnsafeJSOptIn(t *testing.T) {
	ctx := context.Background()
	cs, cleanup := connectInMemory(t, Options{EnableUnsafeJS: true})
	defer cleanup()

	list, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	found := false
	for _, tool := range list.Tools {
		if tool.Name == "pomelli_js" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected pomelli_js when EnableUnsafeJS=true")
	}
}
