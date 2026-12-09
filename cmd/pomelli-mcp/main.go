package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/ricotrevisan/pomelli-mcp/internal/driver"
	"github.com/ricotrevisan/pomelli-mcp/internal/mcpserver"
	"github.com/ricotrevisan/pomelli-mcp/internal/ops"
)

var version = "0.5.0-go"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	drv := driver.New(driver.DefaultConfig())
	defer drv.Close()

	// No subcommand (or `serve`) starts the MCP stdio server.
	if len(os.Args) < 2 || os.Args[1] == "serve" {
		srv := mcpserver.New(drv, mcpserver.Options{
			Version:        version,
			EnableUnsafeJS: mcpserver.EnableUnsafeJSFromEnv(),
		})
		if err := srv.Run(ctx, &mcp.StdioTransport{}); err != nil {
			fmt.Fprintf(os.Stderr, "pomelli-mcp error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	cmd := os.Args[1]
	args := os.Args[2:]
	if cmd == "-h" || cmd == "--help" || cmd == "help" {
		printUsage()
		return
	}
	if cmd == "-v" || cmd == "--version" || cmd == "version" {
		fmt.Println(version)
		return
	}

	res, err := runCLI(ctx, drv, cmd, args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(res); err != nil {
		fmt.Fprintf(os.Stderr, "encode output: %v\n", err)
		os.Exit(1)
	}
}

func runCLI(ctx context.Context, drv *driver.Client, cmd string, args []string) (any, error) {
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	accountFlag := fs.Int("account", 0, "optional Google account index (0 for /pomelli, N>0 for /u/N/pomelli; overrides POMELLI_ACCOUNT)")

	parse := func() (context.Context, error) {
		if err := fs.Parse(args); err != nil {
			return ctx, err
		}
		accountSet := false
		fs.Visit(func(f *flag.Flag) {
			if f.Name == "account" {
				accountSet = true
			}
		})
		if accountSet {
			return driver.WithAccount(ctx, *accountFlag), nil
		}
		return ctx, nil
	}

	switch cmd {
	case "doctor":
		noUpdateCheck := fs.Bool("no-update-check", false, "skip checking GitHub Releases for newer versions")
		skipSession := fs.Bool("skip-session", false, "skip attaching to Pomelli tab (only check CDP /json/version + harnesses)")
		deep := fs.Bool("deep", false, "run zero-quota passive RPC capture + sage decoder schema-drift canary")
		repo := fs.String("repo", ops.DefaultRepo, "GitHub owner/repo for release check")
		cctx, err := parse()
		if err != nil {
			return nil, err
		}
		cfg := driver.DefaultConfig()
		if acct, ok := driver.AccountFromContext(cctx); ok {
			cfg.Account = acct
		}
		return ops.RunDoctor(cctx, drv, ops.DoctorOptions{
			Version:     version,
			Repo:        *repo,
			Config:      cfg,
			CheckUpdate: !*noUpdateCheck,
			SkipSession: *skipSession,
			Deep:        *deep,
		}), nil

	case "self-update":
		target := fs.String("version", "", "target release tag (default: latest GitHub release)")
		checkOnly := fs.Bool("check", false, "check whether an update is available without installing")
		force := fs.Bool("force", false, "reinstall even if already on target version")
		repo := fs.String("repo", ops.DefaultRepo, "GitHub owner/repo")
		cctx, err := parse()
		if err != nil {
			return nil, err
		}
		return ops.SelfUpdate(cctx, ops.UpdateOptions{
			CurrentVersion: version,
			TargetVersion:  *target,
			Repo:           *repo,
			CheckOnly:      *checkOnly,
			Force:          *force,
		})

	case "status":
		cctx, err := parse()
		if err != nil {
			return nil, err
		}
		return drv.Status(cctx)

	case "snapshot":
		cctx, err := parse()
		if err != nil {
			return nil, err
		}
		return drv.Snapshot(cctx)

	case "shot":
		tag := fs.String("tag", "shot", "screenshot filename prefix")
		cctx, err := parse()
		if err != nil {
			return nil, err
		}
		return drv.Shot(cctx, *tag)

	case "goto":
		rawURL := fs.String("url", "", "Pomelli URL to navigate to (required)")
		cctx, err := parse()
		if err != nil {
			return nil, err
		}
		if *rawURL == "" {
			return nil, fmt.Errorf("--url is required")
		}
		return drv.Goto(cctx, *rawURL)

	case "click":
		text := fs.String("text", "", "visible text or aria-label to click (required)")
		index := fs.Int("index", -1, "optional 0-based match index when multiple elements match")
		allowGlobal := fs.Bool("allow-global-menu", false, "allow clicking top-bar account overflow/destructive menu items")
		cctx, err := parse()
		if err != nil {
			return nil, err
		}
		if *text == "" {
			return nil, fmt.Errorf("--text is required")
		}
		return drv.ClickTextWithOptions(cctx, *text, driver.ClickOptions{
			Index:           *index,
			AllowGlobalMenu: *allowGlobal,
		})

	case "upload":
		text := fs.String("text", "", "visible upload button text (required)")
		filePath := fs.String("file", "", "local file path to upload (required)")
		cctx, err := parse()
		if err != nil {
			return nil, err
		}
		if *text == "" || *filePath == "" {
			return nil, fmt.Errorf("--text and --file are required")
		}
		return drv.UploadVia(cctx, *text, *filePath)

	case "fill":
		value := fs.String("value", "", "value to fill (required)")
		sel := fs.String("sel", "", "optional CSS selector")
		cctx, err := parse()
		if err != nil {
			return nil, err
		}
		if *value == "" {
			return nil, fmt.Errorf("--value is required")
		}
		return drv.FillFirstInput(cctx, *value, *sel)

	case "type":
		text := fs.String("text", "", "text to type (required)")
		cctx, err := parse()
		if err != nil {
			return nil, err
		}
		if *text == "" {
			return nil, fmt.Errorf("--text is required")
		}
		return drv.TypeText(cctx, *text)

	case "key":
		text := fs.String("text", "", "key or chord to press, e.g. Enter, Meta+a (required)")
		cctx, err := parse()
		if err != nil {
			return nil, err
		}
		if *text == "" {
			return nil, fmt.Errorf("--text is required")
		}
		return drv.PressKey(cctx, *text)

	case "read":
		cctx, err := parse()
		if err != nil {
			return nil, err
		}
		return drv.ReadPage(cctx)

	case "wait":
		timeout := fs.Int("timeout", 300, "timeout in seconds")
		cctx, err := parse()
		if err != nil {
			return nil, err
		}
		return drv.WaitIdle(cctx, time.Duration(*timeout)*time.Second)

	case "dna":
		rawURL := fs.String("url", "", "business website URL (required)")
		cctx, err := parse()
		if err != nil {
			return nil, err
		}
		if *rawURL == "" {
			return nil, fmt.Errorf("--url is required")
		}
		return drv.ExtractDNA(cctx, *rawURL)

	case "campaign":
		brief := fs.String("brief", "", "campaign brief text (required)")
		aspect := fs.String("aspect", "", "optional aspect ratio: story, square, or feed")
		cctx, err := parse()
		if err != nil {
			return nil, err
		}
		if *brief == "" {
			return nil, fmt.Errorf("--brief is required")
		}
		return drv.CreateCampaign(cctx, *brief, *aspect)

	case "get-campaign":
		campURL := fs.String("url", "", "optional Pomelli campaign URL (defaults to current tab)")
		disableRPC := fs.Bool("disable-rpc", false, "force DOM-only fallback inspection")
		settleS := fs.Int("settle", 4, "seconds to wait for LabsSageService RPC responses")
		cctx, err := parse()
		if err != nil {
			return nil, err
		}
		return drv.GetCampaign(cctx, driver.GetCampaignOptions{
			CampaignURL: *campURL,
			DisableRPC:  *disableRPC,
			Settle:      time.Duration(*settleS) * time.Second,
		})

	case "photoshoot":
		prompt := fs.String("prompt", "", "text prompt for 'Generate or edit an image'")
		imagePath := fs.String("image", "", "local product image path for product photoshoot")
		assetIndex := fs.Int("asset-index", -1, "0-based DNA/Catalog asset index for product photoshoot")
		aspect := fs.String("aspect", "", "optional aspect ratio: story, square, or feed")
		outDir := fs.String("out", "", "optional directory to download generated images")
		timeout := fs.Int("timeout", 300, "timeout in seconds")
		cctx, err := parse()
		if err != nil {
			return nil, err
		}
		return drv.CreatePhotoshoot(cctx, driver.PhotoshootOptions{
			Prompt:      *prompt,
			ImagePath:   *imagePath,
			AssetIndex:  *assetIndex,
			AspectRatio: *aspect,
			OutDir:      *outDir,
			Timeout:     time.Duration(*timeout) * time.Second,
		})

	case "brand-book":
		coverIndex := fs.Int("cover", 0, "0-based cover index in Brand Book wizard")
		timeout := fs.Int("timeout", 300, "timeout in seconds")
		cctx, err := parse()
		if err != nil {
			return nil, err
		}
		return drv.CreateBrandBook(cctx, driver.BrandBookOptions{
			CoverIndex: *coverIndex,
			Timeout:    time.Duration(*timeout) * time.Second,
		})

	case "download":
		outDir := fs.String("out", "downloads", "output directory")
		campURL := fs.String("campaign-url", "", "optional Pomelli campaign URL for Campaign Packet download")
		minPx := fs.Int("min-px", 200, "minimum width/height in pixels")
		disableRPC := fs.Bool("disable-rpc", false, "force DOM-only fallback download")
		cctx, err := parse()
		if err != nil {
			return nil, err
		}
		return drv.DownloadAssets(cctx, driver.DownloadOptions{
			OutDir:      *outDir,
			MinPx:       *minPx,
			CampaignURL: *campURL,
			DisableRPC:  *disableRPC,
		})

	case "js":
		expr := fs.String("expr", "", "JS expression to evaluate (required)")
		cctx, err := parse()
		if err != nil {
			return nil, err
		}
		if *expr == "" {
			return nil, fmt.Errorf("--expr is required")
		}
		return drv.EvalJS(cctx, *expr)

	case "rpc-capture":
		rawURL := fs.String("url", "", "optional Pomelli URL to navigate to before capturing")
		reload := fs.Bool("reload", true, "reload the page if already on target URL (or if --url is omitted)")
		settleS := fs.Int("settle", 4, "seconds to wait for LabsSageService RPC responses after hydration")
		outFile := fs.String("out", "", "optional file path to write JSON capture fixture")
		redact := fs.Bool("redact", true, "redact emails and non-Google domains in captured bodies")
		cctx, err := parse()
		if err != nil {
			return nil, err
		}
		return drv.CaptureLabsSageRPCs(cctx, driver.RPCCaptureOptions{
			URL:     *rawURL,
			Reload:  *reload,
			Settle:  time.Duration(*settleS) * time.Second,
			OutFile: *outFile,
			Redact:  *redact,
		})

	default:
		printUsage()
		return nil, fmt.Errorf("unknown command %q", cmd)
	}
}

func printUsage() {
	fmt.Fprintf(os.Stderr, `pomelli-mcp %s — MCP server + native CDP driver for Google Pomelli (Go)

Usage:
  pomelli-mcp                        Run as an MCP stdio server (default)
  pomelli-mcp serve                  Run as an MCP stdio server
  pomelli-mcp <command> [flags]      Run a one-shot CLI command

Common CLI Flag (all commands):
  --account <N>                      Google account index (0=/pomelli, N>0=/u/N/pomelli; overrides POMELLI_ACCOUNT)

CLI Commands:
  doctor [--deep] [--no-update-check] [--skip-session] Diagnose CDP, Pomelli session, RPC canary, release & harnesses
  self-update [--check] [--version vX.Y.Z] [--force]  Checksum-verified in-place binary upgrade from GitHub Releases
  status                             Session state (account, email, logged in, geo, ready, profile/onboarding)
  snapshot                           Dump visible UI elements, cards, headings + screenshot
  shot [--tag name]                  Take a screenshot
  goto --url <url>                   Navigate to a Pomelli URL
  click --text "<text>" [--index N]  Click visible element (guards against ambiguous & global-menu clicks)
  upload --text "<btn>" --file <p>   Upload file safely via CDP file chooser interception
  fill --value "<v>" [--sel <css>]   Fill first visible editable input
  type --text "<text>"               Insert text into focused element
  key --text "<key>"                 Press key or chord (Enter, Escape, Meta+a...)
  read                               Read visible page text (up to 12,000 chars)
  wait [--timeout 300]               Wait for UI progress indicators to settle (ignores sidebar Catalog status)
  dna --url <business-url>           Extract Business DNA from website URL (onboarding only; auto-advances Welcome)
  campaign --brief "<brief>" [--aspect square] Create a campaign from a brief
  get-campaign [--url <campaign-url>] [--disable-rpc] Structured Campaign Packet (state + per-creative copy/URLs)
  photoshoot --prompt "<p>" [--aspect square] [--out dir] Run Photoshoot (prompt or --image/--asset-index)
  brand-book [--cover 0]             Open or generate the Brand Book
  download [--out dir] [--campaign-url <url>] [--disable-rpc] Download campaign-scoped assets + manifest.json
  rpc-capture [--url <url>] [--out file] Passively capture redacted LabsSageService RPCs over CDP
  js --expr "<js>"                   Evaluate JS on the Pomelli page

Environment:
  POMELLI_CDP_URL                    CDP endpoint (default: http://localhost:9222)
  POMELLI_ACCOUNT                    Default Google account index (default: 0)
  POMELLI_DEBUG_DIR                  Screenshot directory (default: ./.debug)
  POMELLI_ALLOW_ANY_URL              Set to 1 to allow goto outside labs.google.com/(u/<N>/)?pomelli
  POMELLI_ENABLE_UNSAFE_JS           Set to 1 to expose pomelli_js in MCP mode
`, version)
}
