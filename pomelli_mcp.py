#!/usr/bin/env python3
"""
pomelli_mcp.py — MCP server for Pomelli (Google Labs) via CDP.

Exposes Pomelli as MCP tools by driving YOUR OWN logged-in Chrome session
(Chrome DevTools Protocol attach). No credentials handled, no API keys —
Pomelli has no public API, so this bridges the web UI.

Register with Claude Code:
  claude mcp add pomelli -- /path/to/.venv/bin/python /absolute/path/to/pomelli_mcp.py

Requires Chrome (or Chromium/Brave) running with:
  --remote-debugging-port=9222 --user-data-dir=<dedicated profile>
and a one-time Google sign-in at https://labs.google.com/pomelli in that window.

Environment:
  POMELLI_CDP_URL          CDP endpoint (default: http://localhost:9222)
  POMELLI_ALLOW_ANY_URL    Set to 1 to allow pomelli_goto outside labs.google.com/pomelli
  POMELLI_ENABLE_UNSAFE_JS Set to 1 to expose the pomelli_js arbitrary-JS escape hatch
"""
import asyncio
import json
import os
import sys
from contextlib import asynccontextmanager
from pathlib import Path

sys.path.insert(0, str(Path(__file__).parent))
from playwright.async_api import async_playwright
import pomelli_driver as d

try:
    from mcp.server.mcpserver import MCPServer
    from mcp.server.mcpserver.exceptions import ToolError
except ImportError:  # mcp < 2.0
    from mcp.server.fastmcp import FastMCP as MCPServer
    from mcp.server.fastmcp.exceptions import ToolError


class _SessionManager:
    """Maintains a single persistent Playwright/CDP session guarded by an asyncio.Lock.

    Keeping one CDP connection across MCP tool calls preserves open dropdowns and modals
    in Pomelli and prevents concurrent tool invocations from racing on the same tab.
    """

    def __init__(self) -> None:
        self._lock = asyncio.Lock()
        self._pw_cm = None
        self._pw = None
        self._browser = None
        self._page = None

    async def _reset(self) -> None:
        self._page = None
        self._browser = None
        if self._pw_cm is not None:
            try:
                await self._pw_cm.__aexit__(None, None, None)
            except Exception:
                pass
            self._pw_cm = None
            self._pw = None

    async def _ensure_page(self):
        if (
            self._browser is not None
            and self._browser.is_connected()
            and self._page is not None
            and not self._page.is_closed()
        ):
            return self._page

        await self._reset()
        self._pw_cm = async_playwright()
        self._pw = await self._pw_cm.__aenter__()
        try:
            self._browser, self._page = await d.attach(self._pw)
        except Exception:
            await self._reset()
            raise
        return self._page

    async def run(self, fn, *args, **kwargs):
        async with self._lock:
            try:
                page = await self._ensure_page()
                return await fn(page, *args, **kwargs)
            except (ValueError, FileNotFoundError, RuntimeError) as exc:
                if (
                    self._browser is None
                    or not self._browser.is_connected()
                    or self._page is None
                    or self._page.is_closed()
                ):
                    await self._reset()
                raise ToolError(str(exc)) from exc
            except Exception:
                # If the browser/page died underneath us, reset so the next call reconnects cleanly.
                if (
                    self._browser is None
                    or not self._browser.is_connected()
                    or self._page is None
                    or self._page.is_closed()
                ):
                    await self._reset()
                raise

    async def close(self) -> None:
        async with self._lock:
            await self._reset()


_session = _SessionManager()


@asynccontextmanager
async def _lifespan(_server):
    try:
        yield {}
    finally:
        await _session.close()


mcp = MCPServer("pomelli", lifespan=_lifespan)


def _j(obj) -> str:
    return json.dumps(obj, ensure_ascii=False, indent=2)


@mcp.tool()
async def pomelli_status() -> str:
    """Pomelli session state: logged in, geo availability, ready. Includes a screenshot path."""
    return _j(await _session.run(d.status))


@mcp.tool()
async def pomelli_snapshot() -> str:
    """Dump of visible Pomelli UI elements (buttons, inputs, headings) + screenshot.
    Use this to decide the next click/fill."""
    return _j(await _session.run(d.snapshot))


@mcp.tool()
async def pomelli_goto(url: str) -> str:
    """Navigate the Pomelli tab to a Pomelli URL (e.g. a specific campaign).
    Restricted to https://labs.google.com/pomelli* unless POMELLI_ALLOW_ANY_URL=1."""
    try:
        safe_url = d.validate_pomelli_url(url)
    except ValueError as exc:
        raise ToolError(str(exc)) from exc

    async def go(page):
        await page.goto(safe_url, wait_until="domcontentloaded")
        await page.wait_for_timeout(2000)
        return {"url": page.url, "screenshot": await d.shot(page, "goto")}

    return _j(await _session.run(go))


@mcp.tool()
async def pomelli_click(text: str) -> str:
    """Click the visible element whose text/aria-label contains `text` (case-insensitive).
    WARNING: NEVER use this on file-upload buttons — clicking them opens a native OS dialog
    that freezes Chrome and CDP. Always use `pomelli_upload` for file uploads."""
    async def go(page):
        r = await d.click_text(page, text)
        r["screenshot"] = await d.shot(page, "click")
        return r

    return _j(await _session.run(go))


@mcp.tool()
async def pomelli_upload(click_target: str, file_path: str) -> str:
    """Safely upload a local file by intercepting Chrome's file chooser BEFORE clicking
    `click_target`. Use this instead of `pomelli_click` for any upload trigger."""
    async def go(page):
        r = await d.upload_via(page, click_target, file_path)
        r["screenshot"] = await d.shot(page, "upload")
        return r

    return _j(await _session.run(go))


@mcp.tool()
async def pomelli_fill(value: str, selector: str = "") -> str:
    """Fill the first visible input/textarea (or the given CSS `selector`) with `value`."""
    return _j(await _session.run(d.fill_first_input, value, selector or None))


@mcp.tool()
async def pomelli_press(key: str) -> str:
    """Press a key on the page (Enter, Escape, Tab, Meta+a, Control+a...)."""
    async def go(page):
        await page.keyboard.press(key)
        await page.wait_for_timeout(500)
        return {"pressed": key}

    return _j(await _session.run(go))


@mcp.tool()
async def pomelli_extract_dna(business_url: str) -> str:
    """Extract the Business DNA in Pomelli from a business website URL (full flow:
    paste URL -> submit -> wait for analysis). Takes 1-5 minutes."""
    return _j(await _session.run(d.extract_dna, business_url))


@mcp.tool()
async def pomelli_create_campaign(brief: str) -> str:
    """Create a full campaign from a text brief: fill prompt -> Generate Brief ->
    Confirm -> returns the campaign URL. Creatives keep rendering server-side for
    a few minutes; call pomelli_wait_done before downloading assets.
    Tip: Pomelli's UI is English-only, but adding 'Write the copy in Spanish'
    (or any language) to the brief usually works."""
    async def go(page):
        await page.goto(d.APP_URL, wait_until="domcontentloaded")
        st = await d.status(page)
        if not st["ready"]:
            return {
                "ok": False,
                "error": "Pomelli session is not ready (sign in or check geo availability first).",
                "status": st,
            }

        await page.wait_for_timeout(2000)
        await d.fill_first_input(page, brief)
        await page.wait_for_timeout(500)
        await d.click_text(page, "Generate Brief")

        brief_ready = True
        try:
            await page.wait_for_selector("text=Campaign Brief", timeout=180_000)
        except Exception:
            brief_ready = False

        idle_brief = await d.wait_idle(page, timeout_s=180)
        if not brief_ready:
            body = await d._body_text(page)
            return {
                "ok": False,
                "error": "Timed out waiting for 'Campaign Brief' screen.",
                "idle": idle_brief,
                "url": page.url,
                "body": body[:2200],
                "screenshot": await d.shot(page, "campaign-brief-timeout"),
            }

        await page.wait_for_timeout(1000)
        await d.click_text(page, "Confirm")

        campaign_reached = True
        try:
            await page.wait_for_url("**/campaigns/**", timeout=240_000)
        except Exception:
            campaign_reached = "/campaigns/" in page.url

        idle_campaign = await d.wait_idle(page, timeout_s=180)
        await page.wait_for_timeout(2000)
        body = await d._body_text(page)
        body_lc = body.lower()
        failed_detected = "failed" in body_lc or "high demand" in body_lc
        return {
            "ok": campaign_reached and not failed_detected,
            "campaign_reached": campaign_reached,
            "idle": idle_campaign,
            "failed_detected": failed_detected,
            "url": page.url,
            "body": body[:2200],
            "screenshot": await d.shot(page, "campaign"),
        }

    return _j(await _session.run(go))


@mcp.tool()
async def pomelli_wait_done(timeout_s: int = 300) -> str:
    """Wait until Pomelli finishes generating (progress indicators settle).
    Always call this before downloading assets — grabbing early returns stale content."""
    async def go(page):
        return {
            "idle": await d.wait_idle(page, timeout_s=timeout_s),
            "screenshot": await d.shot(page, "wait"),
        }

    return _j(await _session.run(go))


@mcp.tool()
async def pomelli_read_page() -> str:
    """Full visible text of the current page (to read DNA, campaign ideas, copy)."""
    async def go(page):
        body = await d._body_text(page)
        return {"url": page.url, "body": body[:12000]}

    return _j(await _session.run(go))


@mcp.tool()
async def pomelli_download_assets(out_dir: str) -> str:
    """Download all large visible images (generated assets) to `out_dir`.
    Scroll/lazy-load is NOT handled here — use pomelli_goto + pomelli_wait_done first."""
    return _j(await _session.run(d.download_images, out_dir))


if os.environ.get("POMELLI_ENABLE_UNSAFE_JS", "").lower() in ("1", "true", "yes"):
    @mcp.tool()
    async def pomelli_js(expr: str) -> str:
        """Evaluate arbitrary JS on the Pomelli page (disabled by default; enable with POMELLI_ENABLE_UNSAFE_JS=1)."""
        async def go(page):
            return {"result": await page.evaluate(expr)}

        return _j(await _session.run(go))


if __name__ == "__main__":
    mcp.run()
