#!/usr/bin/env python3
"""
pomelli_mcp.py — MCP server for Pomelli (Google Labs) via CDP.

Exposes Pomelli as MCP tools by driving YOUR OWN logged-in Chrome session
(Chrome DevTools Protocol attach). No credentials handled, no API keys —
Pomelli has no public API, so this bridges the web UI.

Register with Claude Code:
  claude mcp add pomelli -- python /absolute/path/to/pomelli_mcp.py

Requires Chrome running with:
  --remote-debugging-port=9222 --user-data-dir=<dedicated profile>
and a one-time Google sign-in at https://labs.google.com/pomelli in that window.

Environment:
  POMELLI_CDP_URL   CDP endpoint (default: http://localhost:9222)
"""
import json
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).parent))
from playwright.async_api import async_playwright
import pomelli_driver as d
from mcp.server.fastmcp import FastMCP

mcp = FastMCP("pomelli")


async def _run(fn, *args, **kwargs):
    async with async_playwright() as p:
        browser, page = await d.attach(p)
        return await fn(page, *args, **kwargs)


def _j(obj) -> str:
    return json.dumps(obj, ensure_ascii=False, indent=2)


@mcp.tool()
async def pomelli_status() -> str:
    """Pomelli session state: logged in, geo availability, ready. Includes a screenshot path."""
    return _j(await _run(d.status))


@mcp.tool()
async def pomelli_snapshot() -> str:
    """Dump of visible Pomelli UI elements (buttons, inputs, headings) + screenshot.
    Use this to decide the next click/fill."""
    return _j(await _run(d.snapshot))


@mcp.tool()
async def pomelli_goto(url: str) -> str:
    """Navigate the Pomelli tab to a URL (e.g. a specific campaign)."""
    async def go(page):
        await page.goto(url, wait_until="domcontentloaded")
        await page.wait_for_timeout(2000)
        return {"url": page.url, "screenshot": await d.shot(page, "goto")}
    return _j(await _run(go))


@mcp.tool()
async def pomelli_click(text: str) -> str:
    """Click the visible element whose text/aria-label contains `text` (case-insensitive)."""
    async def go(page):
        r = await d.click_text(page, text)
        r["screenshot"] = await d.shot(page, "click")
        return r
    return _j(await _run(go))


@mcp.tool()
async def pomelli_fill(value: str, selector: str = "") -> str:
    """Fill the first visible input/textarea (or the given CSS `selector`) with `value`."""
    return _j(await _run(d.fill_first_input, value, selector or None))


@mcp.tool()
async def pomelli_press(key: str) -> str:
    """Press a key on the page (Enter, Escape, Tab, Control+a...)."""
    async def go(page):
        await page.keyboard.press(key)
        await page.wait_for_timeout(500)
        return {"pressed": key}
    return _j(await _run(go))


@mcp.tool()
async def pomelli_extract_dna(business_url: str) -> str:
    """Extract the Business DNA in Pomelli from a business website URL (full flow:
    paste URL → submit → wait for analysis). Takes 1-5 minutes."""
    return _j(await _run(d.extract_dna, business_url))


@mcp.tool()
async def pomelli_create_campaign(brief: str) -> str:
    """Create a full campaign from a text brief: fill prompt → Generate Brief →
    Confirm → returns the campaign URL. Creatives keep rendering server-side for
    a few minutes; call pomelli_wait_done before downloading assets.
    Tip: Pomelli's UI is English-only, but adding 'Write the copy in Spanish'
    (or any language) to the brief usually works."""
    async def go(page):
        await page.goto(d.APP_URL, wait_until="domcontentloaded")
        await page.wait_for_timeout(3500)
        await d.fill_first_input(page, brief)
        await page.wait_for_timeout(500)
        await d.click_text(page, "Generate Brief")
        try:
            await page.wait_for_selector("text=Campaign Brief", timeout=180_000)
        except Exception:
            pass
        await d.wait_idle(page, timeout_s=180)
        await page.wait_for_timeout(1000)
        await d.click_text(page, "Confirm")
        try:
            await page.wait_for_url("**/campaigns/**", timeout=240_000)
        except Exception:
            pass
        await d.wait_idle(page, timeout_s=180)
        await page.wait_for_timeout(2000)
        body = await page.evaluate("() => document.body.innerText")
        return {"url": page.url, "body": body[:2200], "screenshot": await d.shot(page, "campaign")}
    return _j(await _run(go))


@mcp.tool()
async def pomelli_wait_done(timeout_s: int = 300) -> str:
    """Wait until Pomelli finishes generating ('generating/creating/...' disappears).
    Always call this before downloading assets — grabbing early returns stale content."""
    async def go(page):
        return {"idle": await d.wait_idle(page, timeout_s=timeout_s),
                "screenshot": await d.shot(page, "wait")}
    return _j(await _run(go))


@mcp.tool()
async def pomelli_read_page() -> str:
    """Full visible text of the current page (to read DNA, campaign ideas, copy)."""
    async def go(page):
        body = await page.evaluate("() => document.body.innerText")
        return {"url": page.url, "body": body[:12000]}
    return _j(await _run(go))


@mcp.tool()
async def pomelli_download_assets(out_dir: str) -> str:
    """Download all large visible images (generated assets) to `out_dir`.
    Scroll/lazy-load is NOT handled here — use pomelli_goto + pomelli_wait_done first."""
    return _j(await _run(d.download_images, out_dir))


@mcp.tool()
async def pomelli_js(expr: str) -> str:
    """Evaluate arbitrary JS on the Pomelli page (escape hatch for UI mapping)."""
    async def go(page):
        return {"result": await page.evaluate(expr)}
    return _j(await _run(go))


if __name__ == "__main__":
    mcp.run()
