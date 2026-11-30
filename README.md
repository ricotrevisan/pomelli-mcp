# pomelli-mcp

**Unofficial MCP server + Python driver for [Pomelli](https://labs.google.com/pomelli), Google Labs' AI marketing tool.**

Pomelli builds a "Business DNA" from your website and generates on-brand marketing campaigns (copy + images). It's great — but it has **no public API**. This project bridges that gap: it drives *your own logged-in browser session* via Chrome DevTools Protocol (CDP) + Playwright, and exposes the whole flow as [MCP](https://modelcontextprotocol.io) tools so any MCP client (Claude Code, Claude Desktop, Cursor...) can create campaigns and download assets programmatically.

```
your MCP client ──► pomelli_mcp.py (FastMCP) ──► pomelli_driver.py ──► CDP :9222 ──► your logged-in Chrome ──► Pomelli
```

## Why CDP attach instead of a headless browser?

- **No credentials handled.** You log in once, in a normal visible Chrome window. The session lives in a dedicated Chrome profile. The tool never sees your password.
- **Survives across runs.** No re-login, no cookie juggling.
- The same pattern works for automating any logged-in web app that lacks an API.

## Setup

### 1. Install

```bash
pip install -r requirements.txt
playwright install chromium   # only if you don't have Chrome installed
```

### 2. One-time login (the only human step)

Launch Chrome with a dedicated profile and the CDP port open, then sign in to Pomelli:

**Windows (PowerShell):**
```powershell
Start-Process "chrome.exe" -ArgumentList '--remote-debugging-port=9222','--user-data-dir=C:\pomelli-chrome-profile','https://labs.google.com/pomelli'
```

**macOS:**
```bash
open -na "Google Chrome" --args --remote-debugging-port=9222 --user-data-dir="$HOME/.pomelli-chrome-profile" https://labs.google.com/pomelli
# (Brave Browser / Chromium work identically with the same --args)
```

**Linux:**
```bash
google-chrome --remote-debugging-port=9222 --user-data-dir="$HOME/.pomelli-chrome-profile" https://labs.google.com/pomelli
```

Sign in with Google, accept Pomelli's terms. Done forever (the profile persists the session).

### 3. Register the MCP server

**Claude Code:**
```bash
claude mcp add pomelli -- python /absolute/path/to/pomelli_mcp.py
```

**Any other MCP client:** stdio server, command `python pomelli_mcp.py`.

## MCP tools

| Tool | What it does |
|---|---|
| `pomelli_status` | Session state: logged in? geo-available? ready? |
| `pomelli_extract_dna(business_url)` | Build the Business DNA from your website (1-5 min) |
| `pomelli_create_campaign(brief)` | Full flow: brief → Generate Brief → Confirm → campaign URL |
| `pomelli_wait_done(timeout_s)` | Wait until generation finishes (don't download early!) |
| `pomelli_download_assets(out_dir)` | Download all generated images on the current page |
| `pomelli_read_page` | Read the page text (DNA, campaign copy, ideas) |
| `pomelli_snapshot` | Dump visible UI elements + screenshot (for navigation) |
| `pomelli_upload(click_target, file_path)` | Safely upload a local file (intercepts file chooser to avoid Chrome deadlock) |
| `pomelli_goto / click / fill / press` | Low-level escape hatches (`pomelli_goto` restricted to Pomelli URLs by default; set `POMELLI_ENABLE_UNSAFE_JS=1` to enable `pomelli_js`) |

## CLI (no MCP client needed)

```bash
python pomelli_driver.py status
python pomelli_driver.py dna --url https://your-business.com
python examples/create_campaign.py "Lead generation campaign for a family bakery in Austin. Offer: free tasting for catering orders 50+. Friendly tone, no hype. CTA: book via website." ./out
```

## Product Photoshoot & Catalog

Beyond campaigns, Pomelli has a **Photoshoot** section (`/photoshoot`) that takes a *real* product photo and renders professional template shots (flat-lay, on-model, lifestyle) — much higher brand fidelity than letting the model invent your product. See `examples/product_photoshoot.py` for the full automated flow.

There's also a **Catalog** (`/bdna/catalog`): Pomelli scrapes your product website and builds a product catalog usable in campaigns and photoshoots. Trigger it once via the "Get started" button on that page (automatable with `click`).

## Field notes (learned the hard way)

- **Wait for generation to finish before downloading.** Grabbing images early returns stale content. `wait_idle` polls until "generating/creating/..." disappears from the page.
- **Always filter clicks by visibility.** Hidden menu options exist in the DOM; clicking by text alone hits the wrong node.
- **"Experiencing high demand" can kill a whole campaign.** Detect `failed` in the page text and just re-create — it's cheap.
- **Never click an upload button without intercepting the file chooser.** A native OS dialog opens and blocks the entire Chrome process — CDP included. Use the `upload` command (`expect_file_chooser` + `set_files`). If you do get stuck, close the blocked tab via the CDP HTTP endpoint (`/json/close/<targetId>`) — no need to touch the user's desktop.
- **Run multi-step UI flows in ONE session.** Pomelli's dropdowns/modals close when the CDP client reconnects between CLI invocations.
- **Language:** Pomelli's UI is English-only, but adding *"Write the copy in Spanish (Colombia)"* (or any language) to the brief usually produces localized copy. Not 100% consistent — check the output.
- **Free beta limits:** ~300 image generations/month (as of mid-2026).
- Pomelli also has **Photoshoot**, **Catalog** and **Brand Book** sections — automatable with the same low-level tools (`snapshot` + `click` + `fill`).

## Disclaimers

- Unofficial. Not affiliated with or endorsed by Google. "Pomelli" is a Google Labs experiment.
- This automates **your own session** for **your own business content**. Use reasonably; respect [Google's Terms of Service](https://policies.google.com/terms) and Pomelli's usage limits. It may break whenever the Pomelli UI changes.
- Anything generated still needs human review before publishing — AI invents products and mangles prices like everyone else.

## License

MIT
