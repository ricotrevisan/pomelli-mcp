package mcpserver

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/ricotrevisan/pomelli-mcp/internal/driver"
)

// Driver defines the Pomelli CDP operations exposed by the MCP server.
type Driver interface {
	Status(ctx context.Context) (driver.StatusResult, error)
	Snapshot(ctx context.Context) (driver.SnapshotResult, error)
	Goto(ctx context.Context, rawURL string) (driver.GotoResult, error)
	ClickText(ctx context.Context, text string) (driver.ClickResult, error)
	ClickTextWithOptions(ctx context.Context, text string, opts driver.ClickOptions) (driver.ClickResult, error)
	UploadVia(ctx context.Context, clickTarget, filePath string) (driver.UploadResult, error)
	FillFirstInput(ctx context.Context, value, selector string) (driver.FillResult, error)
	PressKey(ctx context.Context, keySpec string) (driver.PressResult, error)
	ExtractDNA(ctx context.Context, businessURL string) (driver.DNAResult, error)
	CreateCampaign(ctx context.Context, brief, aspectRatio string) (driver.CampaignResult, error)
	GetCampaign(ctx context.Context, opts driver.GetCampaignOptions) (driver.CampaignPacket, error)
	CreatePhotoshoot(ctx context.Context, opts driver.PhotoshootOptions) (driver.PhotoshootResult, error)
	CreateBrandBook(ctx context.Context, opts driver.BrandBookOptions) (driver.BrandBookResult, error)
	WaitIdle(ctx context.Context, timeout time.Duration) (driver.WaitResult, error)
	ReadPage(ctx context.Context) (driver.ReadPageResult, error)
	DownloadImages(ctx context.Context, outDir string, minPx int) (driver.DownloadResult, error)
	DownloadAssets(ctx context.Context, opts driver.DownloadOptions) (driver.DownloadResult, error)
	EvalJS(ctx context.Context, expr string) (driver.JSResult, error)
}

// Options configures optional MCP server behaviors.
type Options struct {
	Version        string
	EnableUnsafeJS bool
}

// EnableUnsafeJSFromEnv reports whether POMELLI_ENABLE_UNSAFE_JS is explicitly enabled.
func EnableUnsafeJSFromEnv() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("POMELLI_ENABLE_UNSAFE_JS")))
	return v == "1" || v == "true" || v == "yes"
}

func withOptionalAccount(ctx context.Context, account *int) context.Context {
	if account != nil {
		return driver.WithAccount(ctx, *account)
	}
	return ctx
}

type accountInput struct {
	Account *int `json:"account,omitempty" jsonschema:"Optional Google account index (0 for default /pomelli, N>0 for /u/N/pomelli). Overrides POMELLI_ACCOUNT."`
}

type gotoInput struct {
	URL     string `json:"url" jsonschema:"Pomelli URL to navigate to (restricted to https://labs.google.com/pomelli* and https://labs.google.com/u/<N>/pomelli* unless POMELLI_ALLOW_ANY_URL=1)"`
	Account *int   `json:"account,omitempty" jsonschema:"Optional Google account index (0 for default /pomelli, N>0 for /u/N/pomelli). Overrides POMELLI_ACCOUNT."`
}

type clickInput struct {
	Text    string `json:"text" jsonschema:"Visible text or aria-label substring to click (case-insensitive)"`
	Index   *int   `json:"index,omitempty" jsonschema:"Optional 0-based match index when multiple elements match 'text' (prevents accidental clicks on ambiguous buttons)"`
	Account *int   `json:"account,omitempty" jsonschema:"Optional Google account index (0 for default /pomelli, N>0 for /u/N/pomelli). Overrides POMELLI_ACCOUNT."`
}

type uploadInput struct {
	ClickTarget string `json:"click_target" jsonschema:"Visible text or aria-label of the upload trigger button"`
	FilePath    string `json:"file_path" jsonschema:"Absolute or relative path to the local file to upload"`
	Account     *int   `json:"account,omitempty" jsonschema:"Optional Google account index (0 for default /pomelli, N>0 for /u/N/pomelli). Overrides POMELLI_ACCOUNT."`
}

type fillInput struct {
	Value    string `json:"value" jsonschema:"Text value to enter into the input field"`
	Selector string `json:"selector,omitempty" jsonschema:"Optional CSS selector; defaults to first visible input/textarea/contenteditable"`
	Account  *int   `json:"account,omitempty" jsonschema:"Optional Google account index (0 for default /pomelli, N>0 for /u/N/pomelli). Overrides POMELLI_ACCOUNT."`
}

type pressInput struct {
	Key     string `json:"key" jsonschema:"Key or chord to press, e.g. Enter, Escape, Tab, Meta+a, Control+a"`
	Account *int   `json:"account,omitempty" jsonschema:"Optional Google account index (0 for default /pomelli, N>0 for /u/N/pomelli). Overrides POMELLI_ACCOUNT."`
}

type dnaInput struct {
	BusinessURL string `json:"business_url" jsonschema:"Public website URL to extract Business DNA from"`
	Account     *int   `json:"account,omitempty" jsonschema:"Optional Google account index (0 for default /pomelli, N>0 for /u/N/pomelli). Overrides POMELLI_ACCOUNT."`
}

type campaignInput struct {
	Brief       string `json:"brief" jsonschema:"Marketing campaign brief text"`
	AspectRatio string `json:"aspect_ratio,omitempty" jsonschema:"Optional aspect ratio: story (9:16), square (1:1), or feed (4:5)"`
	Account     *int   `json:"account,omitempty" jsonschema:"Optional Google account index (0 for default /pomelli, N>0 for /u/N/pomelli). Overrides POMELLI_ACCOUNT."`
}

type getCampaignInput struct {
	CampaignURL string `json:"campaign_url,omitempty" jsonschema:"Optional Pomelli campaign URL (https://labs.google.com/pomelli/campaigns/<id>). Defaults to the current tab's campaign."`
	DisableRPC  bool   `json:"disable_rpc,omitempty" jsonschema:"Force DOM-only fallback inspection (source: dom) without passive RPC capture."`
	Account     *int   `json:"account,omitempty" jsonschema:"Optional Google account index (0 for default /pomelli, N>0 for /u/N/pomelli). Overrides POMELLI_ACCOUNT."`
}

type photoshootInput struct {
	Prompt      string `json:"prompt,omitempty" jsonschema:"Text prompt for prompt-based image generation ('Generate or edit an image')"`
	ImagePath   string `json:"image_path,omitempty" jsonschema:"Local product image file path for template-based product photoshoot"`
	AssetIndex  *int   `json:"asset_index,omitempty" jsonschema:"0-based index of an existing Business DNA/Catalog asset for template-based product photoshoot"`
	AspectRatio string `json:"aspect_ratio,omitempty" jsonschema:"Optional aspect ratio: story (9:16), square (1:1), or feed (4:5)"`
	OutDir      string `json:"out_dir,omitempty" jsonschema:"Optional output directory to automatically download generated images"`
	TimeoutS    int    `json:"timeout_s,omitempty" jsonschema:"Maximum seconds to wait for renders (default 300)"`
	Account     *int   `json:"account,omitempty" jsonschema:"Optional Google account index (0 for default /pomelli, N>0 for /u/N/pomelli). Overrides POMELLI_ACCOUNT."`
}

type brandBookInput struct {
	CoverIndex int  `json:"cover_index,omitempty" jsonschema:"0-based cover index in Step 1 of the Brand Book wizard (default 0)"`
	TimeoutS   int  `json:"timeout_s,omitempty" jsonschema:"Maximum seconds to wait for Brand Book generation (default 300)"`
	Account    *int `json:"account,omitempty" jsonschema:"Optional Google account index (0 for default /pomelli, N>0 for /u/N/pomelli). Overrides POMELLI_ACCOUNT."`
}

type waitInput struct {
	TimeoutS int  `json:"timeout_s,omitempty" jsonschema:"Maximum seconds to wait for generation to finish (default 300)"`
	Account  *int `json:"account,omitempty" jsonschema:"Optional Google account index (0 for default /pomelli, N>0 for /u/N/pomelli). Overrides POMELLI_ACCOUNT."`
}

type downloadInput struct {
	OutDir      string `json:"out_dir" jsonschema:"Output directory to save downloaded generated images and manifest.json"`
	CampaignURL string `json:"campaign_url,omitempty" jsonschema:"Optional Pomelli campaign URL to download as a strictly scoped Campaign Packet with manifest.json (defaults to current page)"`
	MinPx       int    `json:"min_px,omitempty" jsonschema:"Minimum natural width/height in pixels (default 200)"`
	DisableRPC  bool   `json:"disable_rpc,omitempty" jsonschema:"Force DOM-only fallback download (source: dom) without passive RPC capture."`
	Account     *int   `json:"account,omitempty" jsonschema:"Optional Google account index (0 for default /pomelli, N>0 for /u/N/pomelli). Overrides POMELLI_ACCOUNT."`
}

type jsInput struct {
	Expr    string `json:"expr" jsonschema:"JavaScript expression or arrow function to evaluate in the Pomelli page"`
	Account *int   `json:"account,omitempty" jsonschema:"Optional Google account index (0 for default /pomelli, N>0 for /u/N/pomelli). Overrides POMELLI_ACCOUNT."`
}

// New creates a configured MCP server wrapping drv.
func New(drv Driver, opts Options) *mcp.Server {
	ver := opts.Version
	if ver == "" {
		ver = "0.5.1-go"
	}
	s := mcp.NewServer(&mcp.Implementation{
		Name:    "pomelli",
		Title:   "Pomelli MCP (Go CDP Driver)",
		Version: ver,
	}, nil)

	mcp.AddTool(s, &mcp.Tool{
		Name:        "pomelli_status",
		Description: "Pomelli session state: active account index, signed-in email (if readable), logged in, geo availability, ready, and Business Profile / onboarding state (`profile_state`: exists, onboarding, or unknown). Accepts optional `account` index overriding POMELLI_ACCOUNT. Includes a screenshot path.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in accountInput) (*mcp.CallToolResult, driver.StatusResult, error) {
		res, err := drv.Status(withOptionalAccount(ctx, in.Account))
		return nil, res, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "pomelli_snapshot",
		Description: "Dump visible Pomelli UI elements (buttons, inputs, clickable cards, headings) + screenshot for the selected account. Use this to decide the next click/fill.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in accountInput) (*mcp.CallToolResult, driver.SnapshotResult, error) {
		res, err := drv.Snapshot(withOptionalAccount(ctx, in.Account))
		return nil, res, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "pomelli_goto",
		Description: "Navigate the selected account's Pomelli tab to a Pomelli URL (e.g. a specific campaign or /u/1/pomelli/onboarding). Restricted to https://labs.google.com/pomelli* and https://labs.google.com/u/<N>/pomelli* unless POMELLI_ALLOW_ANY_URL=1.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in gotoInput) (*mcp.CallToolResult, driver.GotoResult, error) {
		res, err := drv.Goto(withOptionalAccount(ctx, in.Account), in.URL)
		return nil, res, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "pomelli_click",
		Description: "Click the visible element whose text or aria-label contains `text` (case-insensitive) on the selected account's tab. Refuses ambiguous matches (returning candidate indices) and blocks top-bar global/destructive menus. Pass optional `index` to disambiguate. For file upload buttons, always prefer `pomelli_upload`.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in clickInput) (*mcp.CallToolResult, driver.ClickResult, error) {
		idx := -1
		if in.Index != nil {
			idx = *in.Index
		}
		res, err := drv.ClickTextWithOptions(withOptionalAccount(ctx, in.Account), in.Text, driver.ClickOptions{Index: idx})
		return nil, res, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "pomelli_upload",
		Description: "Safely upload a local file on the selected account's tab by intercepting Chrome's file chooser over CDP BEFORE clicking `click_target`, preventing native OS dialogs from blocking Chrome. Supports optional `account` index.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in uploadInput) (*mcp.CallToolResult, driver.UploadResult, error) {
		res, err := drv.UploadVia(withOptionalAccount(ctx, in.Account), in.ClickTarget, in.FilePath)
		return nil, res, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "pomelli_fill",
		Description: "Fill the first visible input/textarea/contenteditable (or the given CSS `selector`) with `value` on the selected account's tab.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in fillInput) (*mcp.CallToolResult, driver.FillResult, error) {
		res, err := drv.FillFirstInput(withOptionalAccount(ctx, in.Account), in.Value, in.Selector)
		return nil, res, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "pomelli_press",
		Description: "Press a key or chord on the selected account's page (Enter, Escape, Tab, Meta+a, Control+a...).",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in pressInput) (*mcp.CallToolResult, driver.PressResult, error) {
		res, err := drv.PressKey(withOptionalAccount(ctx, in.Account), in.Key)
		return nil, res, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "pomelli_extract_dna",
		Description: "Extract the Business DNA in Pomelli from a business website URL during onboarding (paste URL -> submit -> wait for analysis). Returns an error if the account already has a Business Profile (never resets an existing profile). Takes 1-5 minutes.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in dnaInput) (*mcp.CallToolResult, driver.DNAResult, error) {
		res, err := drv.ExtractDNA(withOptionalAccount(ctx, in.Account), in.BusinessURL)
		return nil, res, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "pomelli_create_campaign",
		Description: "Create a full campaign from a text brief (with optional aspect_ratio: story/square/feed and optional `account` index): check readiness -> fill prompt -> select aspect ratio -> Generate Brief -> Confirm -> wait for campaign URL. When `idle: true`, no extra `pomelli_wait_done` call is needed.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in campaignInput) (*mcp.CallToolResult, driver.CampaignResult, error) {
		res, err := drv.CreateCampaign(withOptionalAccount(ctx, in.Account), in.Brief, in.AspectRatio)
		return nil, res, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "pomelli_get_campaign",
		Description: "Return structured Campaign Packet metadata via passive RPC capture (with DOM fallback): campaign state (`ready`/`generating`/`failed`), title, summary, brief, and ordered creatives with creative_id, card_url, headline, caption, CTA, resource_id, and image dimensions.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in getCampaignInput) (*mcp.CallToolResult, driver.CampaignPacket, error) {
		res, err := drv.GetCampaign(withOptionalAccount(ctx, in.Account), driver.GetCampaignOptions{
			CampaignURL: in.CampaignURL,
			DisableRPC:  in.DisableRPC,
		})
		return nil, res, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "pomelli_photoshoot",
		Description: "Run a Pomelli Photoshoot: pass `prompt` for 'Generate or edit an image', OR `image_path` / `asset_index` for 'Create a product photoshoot'. Supports `aspect_ratio` (story/square/feed), optional `out_dir` auto-download, and optional `account` index.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in photoshootInput) (*mcp.CallToolResult, driver.PhotoshootResult, error) {
		assetIdx := -1
		if in.AssetIndex != nil {
			assetIdx = *in.AssetIndex
		}
		timeout := 300 * time.Second
		if in.TimeoutS > 0 {
			timeout = time.Duration(in.TimeoutS) * time.Second
		}
		res, err := drv.CreatePhotoshoot(withOptionalAccount(ctx, in.Account), driver.PhotoshootOptions{
			Prompt:      in.Prompt,
			ImagePath:   in.ImagePath,
			AssetIndex:  assetIdx,
			AspectRatio: in.AspectRatio,
			OutDir:      in.OutDir,
			Timeout:     timeout,
		})
		return nil, res, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "pomelli_brand_book",
		Description: "Open Pomelli's Brand Book and complete the 2-step Brand Book wizard (picking `cover_index`, default 0) if not yet generated, returning the Brand Book content and screenshot. Supports optional `account` index.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in brandBookInput) (*mcp.CallToolResult, driver.BrandBookResult, error) {
		timeout := 300 * time.Second
		if in.TimeoutS > 0 {
			timeout = time.Duration(in.TimeoutS) * time.Second
		}
		res, err := drv.CreateBrandBook(withOptionalAccount(ctx, in.Account), driver.BrandBookOptions{
			CoverIndex: in.CoverIndex,
			Timeout:    timeout,
		})
		return nil, res, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "pomelli_wait_done",
		Description: "Wait until Pomelli finishes generating (DOM progress indicators and busy status banners settle) on the selected account's tab. Always call before downloading assets.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in waitInput) (*mcp.CallToolResult, driver.WaitResult, error) {
		timeout := 300 * time.Second
		if in.TimeoutS > 0 {
			timeout = time.Duration(in.TimeoutS) * time.Second
		}
		res, err := drv.WaitIdle(withOptionalAccount(ctx, in.Account), timeout)
		return nil, res, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "pomelli_read_page",
		Description: "Full visible text of the selected account's current page (up to 12,000 chars) to read Business DNA, campaign ideas, and copy.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in accountInput) (*mcp.CallToolResult, driver.ReadPageResult, error) {
		res, err := drv.ReadPage(withOptionalAccount(ctx, in.Account))
		return nil, res, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "pomelli_download_assets",
		Description: "Download generated assets to `out_dir` with deterministic filenames and SHA-256 deduplication. On a campaign page (or when `campaign_url` is passed), strictly filters out unrelated brand-profile/sidebar images and writes `<out_dir>/manifest.json` pairing each creative file with its headline, caption, CTA, dimensions, aspect ratio, card URL, and account/business identity.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in downloadInput) (*mcp.CallToolResult, driver.DownloadResult, error) {
		res, err := drv.DownloadAssets(withOptionalAccount(ctx, in.Account), driver.DownloadOptions{
			OutDir:      in.OutDir,
			MinPx:       in.MinPx,
			CampaignURL: in.CampaignURL,
			DisableRPC:  in.DisableRPC,
		})
		return nil, res, err
	})

	if opts.EnableUnsafeJS {
		mcp.AddTool(s, &mcp.Tool{
			Name:        "pomelli_js",
			Description: "Evaluate arbitrary JavaScript on the selected account's Pomelli page (disabled by default; enabled via POMELLI_ENABLE_UNSAFE_JS=1).",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in jsInput) (*mcp.CallToolResult, driver.JSResult, error) {
			res, err := drv.EvalJS(withOptionalAccount(ctx, in.Account), in.Expr)
			return nil, res, err
		})
	}

	return s
}
