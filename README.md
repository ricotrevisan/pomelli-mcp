# pomelli-mcp (Go rewrite)

**Unofficial MCP server + native CDP driver for [Pomelli](https://labs.google.com/pomelli), Google Labs' AI marketing tool — written in pure Go.**

Single static binary, zero Node.js / Playwright / Python runtime dependencies. It talks directly to your logged-in Chrome / Brave / Chromium browser over Chrome DevTools Protocol (CDP) via [`go-rod/rod`](https://github.com/go-rod/rod) and exposes Pomelli workflows over stdio using the official [`modelcontextprotocol/go-sdk`](https://github.com/modelcontextprotocol/go-sdk).

```text
your MCP client ──► pomelli-mcp (Go binary) ──► CDP ws://localhost:9222 ──► your logged-in Chrome/Brave ──► Pomelli
```

## Key improvements over the original Python prototype

- **Zero runtime dependencies:** One compiled binary (`pomelli-mcp`) serves both MCP stdio and CLI subcommands.
- **Persistent CDP session + mutex locking:** Reuses one WebSocket session across MCP tool calls so Pomelli's dropdowns/modals stay open, and serializes concurrent MCP requests.
- **Protocol-level file chooser interception:** Enables `Page.setInterceptFileChooserDialog` on attach and exposes `pomelli_upload`, preventing native OS file dialogs from deadlocking Chrome.
- **Multi-account (`/u/N/`) support:** Select a default Google account via `POMELLI_ACCOUNT` (default `0`) or override per call with `account` (MCP) / `--account` (CLI). Tab selection is account-aware and never drives another account's tab.
- **Security hardening:** `pomelli_goto` strictly validates `https://labs.google.com/pomelli*` and `https://labs.google.com/u/<N>/pomelli*` (`POMELLI_ALLOW_ANY_URL=1` to override), `pomelli_extract_dna` refuses to run when a Business Profile already exists (never resets), and `pomelli_js` is disabled by default (`POMELLI_ENABLE_UNSAFE_JS=1` to opt in).
- **Accurate state & idle detection:** Detects `/pomelli/about/` and non-English `accounts.google.com` redirects accurately, scopes `wait_idle` to visible progress/status elements (no 5-minute hangs on briefs containing words like "generating" or "building"), and surfaces clickable onboarding cards in `pomelli_snapshot`.
- **Resilient asset downloads:** Supports `http(s):`, `blob:`, and `data:` images, deduplicates by full URL + SHA-256 content hash, maps MIME extensions (`.png`, `.jpg`, `.webp`, `.avif`, `.svg`), and reports per-asset errors.

## Setup

### 1. Install prebuilt binary (recommended — zero dependencies)

Download the latest release binary (`darwin-arm64`, `darwin-amd64`, `linux-amd64`, `linux-arm64`) and wire your harness automatically:

```bash
# OpenClaw node (installs binary, wires ~/.openclaw/openclaw.json, writes isolated CDP service):
curl -fsSL https://raw.githubusercontent.com/ricotrevisan/pomelli-mcp/main/scripts/install-node.sh \
  | bash -s -- --wire openclaw --install-cdp-service

# Other supported harnesses: --wire hermes | pi | claude | antigravity | none
# Preview without mutating anything: add --dry-run
```

Or build from source (requires Go 1.24+):

```bash
go build -o bin/pomelli-mcp ./cmd/pomelli-mcp
```

### 2. One-time browser login

Launch Chrome (or Brave / Chromium) with a dedicated profile and CDP enabled, then sign in to Pomelli:

**macOS:**
```bash
open -na "Google Chrome" --args --remote-debugging-port=9222 --user-data-dir="$HOME/.pomelli-chrome-profile" https://labs.google.com/pomelli
# Brave Browser works identically:
# open -na "Brave Browser" --args --remote-debugging-port=9222 --user-data-dir="$HOME/.pomelli-chrome-profile" https://labs.google.com/pomelli
```

**Linux:**
```bash
google-chrome --remote-debugging-port=9222 --user-data-dir="$HOME/.pomelli-chrome-profile" https://labs.google.com/pomelli
```

**Windows (PowerShell):**
```powershell
Start-Process "chrome.exe" -ArgumentList '--remote-debugging-port=9222','--user-data-dir=C:\pomelli-chrome-profile','https://labs.google.com/pomelli'
```

Sign in with Google and accept Pomelli's terms. The session persists in that profile.

### 3. Register the MCP server

**Claude Code:**
```bash
claude mcp add -s user pomelli -- /absolute/path/to/bin/pomelli-mcp
```

**Any other MCP client:** stdio server, command `/absolute/path/to/bin/pomelli-mcp`.

## MCP tools

Every tool accepts an optional `account` (integer) argument overriding `POMELLI_ACCOUNT` (`0` = `/pomelli`, `N > 0` = `/u/N/pomelli`).

| Tool | What it does |
|---|---|
| `pomelli_status` | Session state: active `account`, `account_email` (if readable), logged in, geo-available, ready, `profile_state` (`exists`/`onboarding`/`unknown`), `has_business_profile`, `in_onboarding` |
| `pomelli_snapshot` | Dump visible UI elements, clickable cards, headings + screenshot |
| `pomelli_read_page` | Read visible page text (DNA, campaign copy, ideas) |
| `pomelli_extract_dna(business_url)` | Build Business DNA from a website URL during onboarding (errors if a profile already exists; never resets) |
| `pomelli_create_campaign(brief, aspect_ratio)` | Full flow: readiness check → brief → optional aspect ratio (`story`/`square`/`feed`) → Generate Brief → Confirm → campaign URL |
| `pomelli_get_campaign(campaign_url)` | Structured Campaign Packet via passive RPC capture (with DOM fallback): state (`ready`/`generating`/`failed`) + per-creative headline, caption, CTA, card URL, dimensions |
| `pomelli_photoshoot(prompt \| image_path \| asset_index, aspect_ratio, out_dir)` | Prompt-based image generation or template-based product photoshoot with optional auto-download |
| `pomelli_brand_book(cover_index)` | Open or generate the Brand Book (completes the 2-step wizard automatically) |
| `pomelli_wait_done(timeout_s)` | Wait until UI progress indicators settle (ignores background sidebar `Catalog: Generating...`) |
| `pomelli_download_assets(out_dir, campaign_url, min_px)` | Campaign-scoped deterministic downloads + `manifest.json` pairing each PNG with caption/headline/CTA/dimensions/account identity |
| `pomelli_upload(click_target, file_path)` | Upload a local file safely via CDP file chooser interception |
| `pomelli_goto / click / fill / press` | Low-level navigation and interaction tools |
| `pomelli_js` | Arbitrary JS evaluation (**disabled by default**; set `POMELLI_ENABLE_UNSAFE_JS=1`) |

## CLI usage (same binary)

```bash
./bin/pomelli-mcp doctor
./bin/pomelli-mcp doctor --deep
./bin/pomelli-mcp self-update --check
./bin/pomelli-mcp self-update
./bin/pomelli-mcp status
./bin/pomelli-mcp status --account 1
./bin/pomelli-mcp snapshot
./bin/pomelli-mcp read
./bin/pomelli-mcp click --text "From scratch"
./bin/pomelli-mcp upload --text "Upload" --file ./product.png
./bin/pomelli-mcp wait --timeout 300
./bin/pomelli-mcp campaign --brief "Developer launch campaign..." --aspect square
./bin/pomelli-mcp get-campaign --url https://labs.google.com/pomelli/campaigns/<id>
./bin/pomelli-mcp photoshoot --prompt "Minimalist studio shot..." --aspect square --out ./out
./bin/pomelli-mcp brand-book --cover 0
./bin/pomelli-mcp download --out ./out --campaign-url https://labs.google.com/pomelli/campaigns/<id>
```

## Reverse-engineered internal API (OpenAPI 3.1)

Pomelli's frontend talks to `https://labssage-pa.clients6.google.com/$rpc/google.internal.labs.sage.v1.LabsSageService/<Method>` using JSPB (`application/json+protobuf`) plus `signaler-pa.googleapis.com` for live render updates.

- OpenAPI 3.1.0 spec (47 RPC methods, 7 live-observed): [docs/pomelli-internal-openapi.yaml](docs/pomelli-internal-openapi.yaml)
- Architecture & auth notes: [docs/internal-api.md](docs/internal-api.md)

## Environment variables

| Variable | Default | Purpose |
|---|---|---|
| `POMELLI_CDP_URL` | `http://localhost:9222` | Chrome CDP HTTP or WebSocket endpoint |
| `POMELLI_ACCOUNT` | `0` | Default Google account index (`0` = `/pomelli`, `N > 0` = `/u/N/pomelli`) |
| `POMELLI_DEBUG_DIR` | `./.debug` | Directory for debug screenshots |
| `POMELLI_ALLOW_ANY_URL` | `0` | Set to `1` to allow `pomelli_goto` outside `https://labs.google.com/(u/<N>/)?pomelli*` |
| `POMELLI_ENABLE_UNSAFE_JS` | `0` | Set to `1` to expose `pomelli_js` in MCP mode |
| `POMELLI_DISABLE_RPC` | `0` | Set to `1` to force DOM-only fallback (`source: dom`) in `get-campaign` / `download` |

## License

MIT
