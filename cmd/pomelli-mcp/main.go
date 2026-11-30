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
)

const version = "0.3.0-go"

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

	switch cmd {
	case "status":
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		return drv.Status(ctx)

	case "snapshot":
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		return drv.Snapshot(ctx)

	case "shot":
		tag := fs.String("tag", "shot", "screenshot filename prefix")
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		return drv.Shot(ctx, *tag)

	case "goto":
		rawURL := fs.String("url", "", "Pomelli URL to navigate to (required)")
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if *rawURL == "" {
			return nil, fmt.Errorf("--url is required")
		}
		return drv.Goto(ctx, *rawURL)

	case "click":
		text := fs.String("text", "", "visible text or aria-label to click (required)")
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if *text == "" {
			return nil, fmt.Errorf("--text is required")
		}
		return drv.ClickText(ctx, *text)

	case "upload":
		text := fs.String("text", "", "visible upload button text (required)")
		filePath := fs.String("file", "", "local file path to upload (required)")
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if *text == "" || *filePath == "" {
			return nil, fmt.Errorf("--text and --file are required")
		}
		return drv.UploadVia(ctx, *text, *filePath)

	case "fill":
		value := fs.String("value", "", "value to fill (required)")
		sel := fs.String("sel", "", "optional CSS selector")
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if *value == "" {
			return nil, fmt.Errorf("--value is required")
		}
		return drv.FillFirstInput(ctx, *value, *sel)

	case "type":
		text := fs.String("text", "", "text to type (required)")
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if *text == "" {
			return nil, fmt.Errorf("--text is required")
		}
		return drv.TypeText(ctx, *text)

	case "key":
		text := fs.String("text", "", "key or chord to press, e.g. Enter, Meta+a (required)")
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if *text == "" {
			return nil, fmt.Errorf("--text is required")
		}
		return drv.PressKey(ctx, *text)

	case "read":
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		return drv.ReadPage(ctx)

	case "wait":
		timeout := fs.Int("timeout", 300, "timeout in seconds")
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		return drv.WaitIdle(ctx, time.Duration(*timeout)*time.Second)

	case "dna":
		rawURL := fs.String("url", "", "business website URL (required)")
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if *rawURL == "" {
			return nil, fmt.Errorf("--url is required")
		}
		return drv.ExtractDNA(ctx, *rawURL)

	case "campaign":
		brief := fs.String("brief", "", "campaign brief text (required)")
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if *brief == "" {
			return nil, fmt.Errorf("--brief is required")
		}
		return drv.CreateCampaign(ctx, *brief)

	case "download":
		outDir := fs.String("out", "downloads", "output directory")
		minPx := fs.Int("min-px", 200, "minimum width/height in pixels")
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		return drv.DownloadImages(ctx, *outDir, *minPx)

	case "js":
		expr := fs.String("expr", "", "JS expression to evaluate (required)")
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if *expr == "" {
			return nil, fmt.Errorf("--expr is required")
		}
		return drv.EvalJS(ctx, *expr)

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

CLI Commands:
  status                             Session state (logged in, geo, ready)
  snapshot                           Dump visible UI elements, cards, headings + screenshot
  shot [--tag name]                  Take a screenshot
  goto --url <url>                   Navigate to a Pomelli URL
  click --text "<text>"              Click visible element matching text/aria-label
  upload --text "<btn>" --file <p>   Upload file safely via CDP file chooser interception
  fill --value "<v>" [--sel <css>]   Fill first visible editable input
  type --text "<text>"               Insert text into focused element
  key --text "<key>"                 Press key or chord (Enter, Escape, Meta+a...)
  read                               Read visible page text (up to 12,000 chars)
  wait [--timeout 300]               Wait for UI progress indicators to settle
  dna --url <business-url>           Extract Business DNA from website URL
  campaign --brief "<brief>"         Create a campaign from a brief
  download [--out dir] [--min-px 200] Download generated assets
  js --expr "<js>"                   Evaluate JS on the Pomelli page

Environment:
  POMELLI_CDP_URL                    CDP endpoint (default: http://localhost:9222)
  POMELLI_DEBUG_DIR                  Screenshot directory (default: ./.debug)
  POMELLI_ALLOW_ANY_URL              Set to 1 to allow goto outside labs.google.com/pomelli
  POMELLI_ENABLE_UNSAFE_JS           Set to 1 to expose pomelli_js in MCP mode
`, version)
}
