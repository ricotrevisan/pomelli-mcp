package driver

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
)

// Config configures the Pomelli CDP driver.
type Config struct {
	CDPURL      string
	DebugDir    string
	AllowAnyURL bool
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
	}
}

// Client manages a single persistent CDP connection and serializes browser operations.
// Keeping one connection open across tool calls preserves Pomelli's dropdowns/modals
// and avoids race conditions across concurrent MCP requests.
type Client struct {
	cfg Config

	mu        sync.Mutex
	cdpCancel context.CancelFunc
	browser   *rod.Browser
	page      *rod.Page
}

// New creates a new lazy-connecting Pomelli CDP client.
func New(cfg Config) *Client {
	if cfg.CDPURL == "" {
		cfg.CDPURL = DefaultCDPURL
	}
	if cfg.DebugDir == "" {
		cfg.DebugDir = filepath.Join(os.TempDir(), "pomelli-mcp-debug")
	}
	return &Client{cfg: cfg}
}

// Close detaches the CDP client without closing the user's Chrome window.
func (c *Client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.resetLocked()
	return nil
}

func (c *Client) resetLocked() {
	c.page = nil
	c.browser = nil
	if c.cdpCancel != nil {
		// Cancel the CDP context to close our WebSocket and goroutines cleanly
		// WITHOUT sending Browser.close (which would quit the user's browser).
		c.cdpCancel()
		c.cdpCancel = nil
	}
}

func (c *Client) pageHealthyLocked(ctx context.Context) bool {
	if c.browser == nil || c.page == nil {
		return false
	}
	_, err := c.page.Context(ctx).Info()
	return err == nil
}

func (c *Client) ensurePageLocked(ctx context.Context) (*rod.Page, error) {
	if c.pageHealthyLocked(ctx) {
		return c.page, nil
	}
	c.resetLocked()

	wsURL, err := ResolveCDPWSURL(ctx, c.cfg.CDPURL)
	if err != nil {
		return nil, err
	}

	cdpCtx, cdpCancel := context.WithCancel(context.Background())
	b := rod.New().ControlURL(wsURL).Context(cdpCtx)
	if err := b.Connect(); err != nil {
		cdpCancel()
		return nil, fmt.Errorf("connect over CDP (%s): %w", wsURL, err)
	}

	pages, err := b.Pages()
	if err != nil {
		cdpCancel()
		return nil, fmt.Errorf("list Chrome tabs: %w", err)
	}

	var target, aboutFallback *rod.Page
	for _, pg := range pages {
		info, err := pg.Info()
		if err != nil {
			continue
		}
		if !IsPomelliURL(info.URL) {
			continue
		}
		if IsPomelliAboutURL(info.URL) {
			if aboutFallback == nil {
				aboutFallback = pg
			}
			continue
		}
		target = pg
		break
	}
	if target == nil {
		target = aboutFallback
	}
	if target == nil {
		pg, err := b.Page(proto.TargetCreateTarget{URL: AppURL})
		if err != nil {
			cdpCancel()
			return nil, fmt.Errorf("open Pomelli tab: %w", err)
		}
		_ = pg.Context(ctx).WaitLoad()
		target = pg
	}

	_, _ = target.Activate()
	// Always intercept native OS file chooser dialogs at the CDP level so an
	// accidental click on an upload button can never deadlock Chrome/CDP.
	_ = proto.PageSetInterceptFileChooserDialog{Enabled: true}.Call(target)

	c.cdpCancel = cdpCancel
	c.browser = b
	c.page = target
	return target, nil
}

func (c *Client) withPage(ctx context.Context, fn func(p *rod.Page) error) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	page, err := c.ensurePageLocked(ctx)
	if err != nil {
		return err
	}
	if err := fn(page.Context(ctx)); err != nil {
		if !c.pageHealthyLocked(ctx) {
			c.resetLocked()
		}
		return err
	}
	return nil
}
