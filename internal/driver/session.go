package driver

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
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
	if c.browser != nil {
		return c.browser, nil
	}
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
	c.cdpCancel = cdpCancel
	c.browser = b
	if c.pages == nil {
		c.pages = make(map[int]*rod.Page)
	}
	return b, nil
}

func (c *Client) pageHealthyForAccountLocked(ctx context.Context, account int) (*rod.Page, bool) {
	if c.browser == nil {
		return nil, false
	}
	pg, ok := c.pages[account]
	if !ok || pg == nil {
		return nil, false
	}
	info, err := pg.Context(ctx).Info()
	if err != nil {
		delete(c.pages, account)
		return nil, false
	}
	if parsed, isPomelli := ParsePomelliURL(info.URL); isPomelli {
		if parsed.Account != account {
			// Tab was manually navigated to a different account; never drive it for this account.
			delete(c.pages, account)
			return nil, false
		}
		if parsed.IsAbout {
			// Re-scan tabs in case a logged-in tab for this account now exists.
			delete(c.pages, account)
			return nil, false
		}
	}
	return pg, true
}

func (c *Client) ensurePageLocked(ctx context.Context, account int) (*rod.Page, error) {
	if pg, ok := c.pageHealthyForAccountLocked(ctx, account); ok {
		_, _ = pg.Activate()
		return pg, nil
	}

	b, err := c.ensureBrowserLocked(ctx)
	if err != nil {
		return nil, err
	}

	pages, err := b.Pages()
	if err != nil {
		// CDP connection may have gone stale; reconnect once.
		c.resetLocked()
		b, err = c.ensureBrowserLocked(ctx)
		if err != nil {
			return nil, err
		}
		pages, err = b.Pages()
		if err != nil {
			c.resetLocked()
			return nil, fmt.Errorf("list Chrome tabs: %w", err)
		}
	}

	validPages := make([]*rod.Page, 0, len(pages))
	urls := make([]string, 0, len(pages))
	for _, pg := range pages {
		info, err := pg.Info()
		if err != nil {
			continue
		}
		validPages = append(validPages, pg)
		urls = append(urls, info.URL)
	}

	var target *rod.Page
	if idx := SelectTabForAccount(urls, account); idx >= 0 {
		target = validPages[idx]
	} else {
		pg, err := b.Page(proto.TargetCreateTarget{URL: PomelliURL(account, "")})
		if err != nil {
			return nil, fmt.Errorf("open Pomelli tab for account %d: %w", account, err)
		}
		_ = pg.Context(ctx).WaitLoad()
		waitForHydration(ctx, pg.Context(ctx), 5*time.Second)
		target = pg
	}

	_, _ = target.Activate()
	// Always intercept native OS file chooser dialogs at the CDP level so an
	// accidental click on an upload button can never deadlock Chrome/CDP.
	_ = proto.PageSetInterceptFileChooserDialog{Enabled: true}.Call(target)

	c.pages[account] = target
	return target, nil
}

func (c *Client) withAccountPage(ctx context.Context, account int, fn func(p *rod.Page) error) error {
	if account < 0 {
		return fmt.Errorf("invalid account index %d: must be >= 0", account)
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	page, err := c.ensurePageLocked(ctx, account)
	if err != nil {
		return err
	}
	if err := fn(page.Context(ctx)); err != nil {
		if _, ok := c.pageHealthyForAccountLocked(ctx, account); !ok {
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
