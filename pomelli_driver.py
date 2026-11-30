#!/usr/bin/env python3
"""
pomelli_driver.py — CDP driver for Pomelli (Google Labs).

Pomelli (https://labs.google.com/pomelli) has no public API. This driver
automates YOUR OWN logged-in browser session via Playwright + Chrome DevTools
Protocol (CDP) attach. It never handles your credentials: you log in once in
a visible Chrome window, and the session persists in that Chrome profile.

One-time setup (the only human step):
  1. Launch Chrome (or Chromium/Brave) with a dedicated profile and CDP open:

     Windows (PowerShell):
       Start-Process "chrome.exe" -ArgumentList '--remote-debugging-port=9222',
         '--user-data-dir=C:\\pomelli-chrome-profile','https://labs.google.com/pomelli'

     macOS:
       open -na "Google Chrome" --args --remote-debugging-port=9222 \
         --user-data-dir="$HOME/.pomelli-chrome-profile" https://labs.google.com/pomelli

     Linux:
       google-chrome --remote-debugging-port=9222 \
         --user-data-dir="$HOME/.pomelli-chrome-profile" https://labs.google.com/pomelli

  2. Sign in with your Google account and accept the Pomelli terms.
     Done — the session persists in the profile, no re-login needed.

Tip: never launch a headed browser from a background/sandboxed process — the
window won't appear. Launch Chrome in the foreground and ATTACH via CDP.

CLI:
  python pomelli_driver.py status                 # session ok? logged in? geo ok?
  python pomelli_driver.py snapshot               # dump visible UI elements + screenshot
  python pomelli_driver.py shot                   # screenshot only
  python pomelli_driver.py goto --url <url>
  python pomelli_driver.py click --text "<visible text>"
  python pomelli_driver.py fill --value "<text>" [--sel "<css selector>"]
  python pomelli_driver.py type --text "<text>"   # types into the focused element
  python pomelli_driver.py key --text "Enter"
  python pomelli_driver.py upload --text "<button>" --file <path>
  python pomelli_driver.py js --expr "<js expression>"
  python pomelli_driver.py dna --url https://your-business.com   # extract Business DNA
  python pomelli_driver.py wait [--timeout 300]   # wait until generation finishes
  python pomelli_driver.py download --out <dir>   # download visible generated images

Environment:
  POMELLI_CDP_URL          CDP endpoint (default: http://localhost:9222)
  POMELLI_DEBUG_DIR        Directory for debug screenshots (default: <repo>/.debug)
  POMELLI_ALLOW_ANY_URL    Set to 1 to disable Pomelli origin restriction on goto
"""
import argparse
import asyncio
import base64
import hashlib
import json
import os
import re
import sys
import time
from pathlib import Path
from urllib.parse import urlparse

from playwright.async_api import async_playwright

CDP = os.environ.get("POMELLI_CDP_URL", "http://localhost:9222")
TOOL_DIR = Path(__file__).parent
DEBUG = Path(os.environ.get("POMELLI_DEBUG_DIR", str(TOOL_DIR / ".debug")))
APP_URL = "https://labs.google.com/pomelli"

ALLOWED_HOSTS = frozenset({"labs.google.com", "labs.google"})
MIME_EXT = {
    "image/png": ".png",
    "image/jpeg": ".jpg",
    "image/jpg": ".jpg",
    "image/webp": ".webp",
    "image/avif": ".avif",
    "image/gif": ".gif",
    "image/svg+xml": ".svg",
}

DEFAULT_BUSY_PHRASES = (
    "generating...",
    "creating...",
    "analyzing...",
    "loading...",
    "building...",
    "generating your",
    "creating your",
    "analyzing your",
    "building your",
    "may take a few minutes",
    "please wait",
)


def is_pomelli_url(url: str) -> bool:
    """Return True if `url` points to Google Labs Pomelli."""
    if not url:
        return False
    parsed = urlparse(url)
    if parsed.scheme not in ("http", "https"):
        return False
    host = (parsed.hostname or "").lower()
    if host not in ALLOWED_HOSTS:
        return False
    path = parsed.path or ""
    return path == "/pomelli" or path.startswith("/pomelli/")


def validate_pomelli_url(url: str, *, allow_any: bool | None = None) -> str:
    """Validate that `url` stays on HTTPS Pomelli unless explicitly overridden."""
    if allow_any is None:
        allow_any = os.environ.get("POMELLI_ALLOW_ANY_URL", "").lower() in ("1", "true", "yes")
    parsed = urlparse(url or "")
    if allow_any:
        if parsed.scheme not in ("http", "https"):
            raise ValueError(f"Unsupported URL scheme: {parsed.scheme!r}")
        return url
    if parsed.scheme != "https" or not is_pomelli_url(url):
        raise ValueError(
            f"Refusing to navigate outside https://labs.google.com/pomelli: {url!r}. "
            "Set POMELLI_ALLOW_ANY_URL=1 to override."
        )
    return url


def _select_all_shortcut() -> str:
    return "Meta+a" if sys.platform == "darwin" else "Control+a"


def _ext_for_content_type(content_type: str) -> str:
    ct = (content_type or "").split(";")[0].strip().lower()
    return MIME_EXT.get(ct, ".jpg")


async def attach(p):
    """Connect to the Chrome CDP endpoint and return (browser, page) on the Pomelli tab."""
    cdp_url = os.environ.get("POMELLI_CDP_URL", CDP)
    browser = await p.chromium.connect_over_cdp(cdp_url)
    if not browser.contexts:
        raise RuntimeError("Chrome CDP has no contexts — is the window closed?")
    ctx = browser.contexts[0]
    page = None
    for pg in ctx.pages:
        if is_pomelli_url(pg.url):
            page = pg
            break
    if page is None:
        page = await ctx.new_page()
        await page.goto(APP_URL, wait_until="domcontentloaded")
    await page.bring_to_front()
    return browser, page


async def shot(page, tag="shot"):
    DEBUG.mkdir(parents=True, exist_ok=True)
    path = DEBUG / f"{tag}-{int(time.time() * 1000)}.png"
    await page.screenshot(path=str(path), full_page=False)
    return str(path)


SNAPSHOT_JS = """() => {
  const out = [];
  const push = (el, kind) => {
    const r = el.getBoundingClientRect();
    if (r.width < 2 || r.height < 2) return;
    const s = getComputedStyle(el);
    if (s.visibility === 'hidden' || s.display === 'none' || s.opacity === '0') return;
    out.push({
      kind, tag: el.tagName.toLowerCase(),
      text: (el.innerText || el.value || el.placeholder || '').trim().slice(0, 140),
      aria: el.getAttribute('aria-label') || '',
      ph: el.getAttribute('placeholder') || '',
      x: Math.round(r.x), y: Math.round(r.y), w: Math.round(r.width), h: Math.round(r.height)
    });
  };
  document.querySelectorAll("button,a,input,textarea,select,[role=button],[role=link],[role=textbox],[role=tab],[contenteditable=true]").forEach(e => push(e, 'ui'));
  document.querySelectorAll("h1,h2,h3,[role=heading]").forEach(e => push(e, 'h'));
  return { url: location.href, title: document.title, els: out.slice(0, 200) };
}"""


async def snapshot(page):
    data = await page.evaluate(SNAPSHOT_JS)
    data["screenshot"] = await shot(page, "snap")
    return data


async def _body_text(page) -> str:
    return await page.evaluate("() => (document.body && document.body.innerText) || ''")


async def status(page):
    """Session heuristics: logged in / geo-blocked / ready."""
    await page.wait_for_timeout(1500)
    body = (await _body_text(page)).lower()
    url = page.url
    parsed = urlparse(url)
    host = (parsed.hostname or "").lower()
    path = (parsed.path or "").rstrip("/")

    on_pomelli = is_pomelli_url(url)
    is_login_host = host == "accounts.google.com"
    is_about_page = on_pomelli and path == "/pomelli/about"

    out = {"url": url, "title": await page.title(), "on_pomelli": on_pomelli}
    out["needs_login"] = (
        is_login_host
        or is_about_page
        or any(k in body for k in ["sign in", "use your google account", "let's get started"])
    )
    out["geo_blocked"] = any(
        k in body for k in ["not available in your country", "isn't available", "not yet available"]
    )
    out["ready"] = on_pomelli and not is_about_page and not out["needs_login"] and not out["geo_blocked"]
    out["screenshot"] = await shot(page, "status")
    return out


async def click_text(page, text):
    """Click the VISIBLE element whose text/aria-label matches.
    Lesson learned: always filter by visibility — hidden menu options exist in the DOM."""
    loc = page.locator(
        "button:visible, a:visible, [role=button]:visible, [role=tab]:visible"
    ).filter(has_text=re.compile(re.escape(text), re.I))
    n = await loc.count()
    if n == 0:
        escaped = json.dumps(text)
        try:
            loc = page.locator(f"[aria-label*={escaped} i]:visible")
            n = await loc.count()
        except Exception:
            n = 0
    if n == 0:
        # fallback 2: JS — any visible element containing the text (clickable cards/divs)
        clicked = await page.evaluate("""(needle) => {
          const lc = needle.toLowerCase();
          const all = [];
          for (const el of document.querySelectorAll('*')) {
            const txt = el.innerText;
            if (!txt || !txt.toLowerCase().includes(lc)) continue;
            const r = el.getBoundingClientRect();
            if (r.width < 2 || r.height < 2) continue;
            const s = getComputedStyle(el);
            if (s.visibility === 'hidden' || s.display === 'none' || s.opacity === '0') continue;
            all.push({ el, len: txt.length });
          }
          if (!all.length) return false;
          // smallest match (most specific), then walk up to a clickable ancestor
          all.sort((a, b) => a.len - b.len);
          let el = all[0].el;
          let target = el;
          for (let i = 0; i < 6 && el; i++, el = el.parentElement) {
            const s = getComputedStyle(el);
            if (s.cursor === 'pointer' || el.onclick || el.getAttribute('role') === 'button') {
              target = el;
              break;
            }
          }
          target.click();
          return true;
        }""", text)
        if clicked:
            await page.wait_for_timeout(800)
            return {"clicked": text, "matches": 1, "via": "js-fallback"}
        raise RuntimeError(f"No visible element matching '{text}'")
    await loc.first.click()
    await page.wait_for_timeout(800)
    return {"clicked": text, "matches": n}


async def upload_via(page, click_target, file_path):
    """Upload a file by intercepting the file chooser BEFORE clicking.
    Hard-won lesson: clicking an upload button without interception opens a NATIVE
    OS dialog that blocks the entire Chrome process (CDP included)."""
    resolved = Path(file_path).expanduser().resolve()
    if not resolved.is_file():
        raise FileNotFoundError(f"Upload file not found: {resolved}")
    async with page.expect_file_chooser(timeout=15000) as fc_info:
        await click_text(page, click_target)
    fc = await fc_info.value
    await fc.set_files(str(resolved))
    await page.wait_for_timeout(1500)
    return {"uploaded": str(resolved), "via": click_target}


async def fill_first_input(page, value, selector=None):
    """Fill the first visible input/textarea/contenteditable (or a given selector)."""
    sel = selector or "input:visible, textarea:visible, [contenteditable=true]:visible, [role=textbox]:visible"
    loc = page.locator(sel).first
    await loc.click()
    try:
        await loc.fill(value)
    except Exception:
        # contenteditable doesn't always support fill() -> select all + replace via keyboard
        await page.keyboard.press(_select_all_shortcut())
        await page.keyboard.press("Backspace")
        await page.keyboard.type(value, delay=20)
    return {"filled": value[:60]}


BUSY_CHECK_JS = """(phrases) => {
  const isVisible = (el) => {
    const r = el.getBoundingClientRect();
    if (r.width < 2 || r.height < 2) return false;
    const s = getComputedStyle(el);
    return s.visibility !== 'hidden' && s.display !== 'none' && s.opacity !== '0';
  };
  const progressSel = [
    '[role="progressbar"]',
    '[aria-busy="true"]',
    'mat-spinner',
    'mat-progress-bar',
    'mat-progress-spinner',
    '[class*="spinner" i]',
    '[class*="skeleton" i]',
    '[class*="shimmer" i]',
  ].join(',');
  for (const el of document.querySelectorAll(progressSel)) {
    if (isVisible(el)) return true;
  }
  const statusSel = '[role="status"], [aria-live], button, [class*="loading" i], [class*="status" i], [class*="progress" i]';
  for (const el of document.querySelectorAll(statusSel)) {
    if (!isVisible(el)) continue;
    const txt = (el.innerText || '').trim().toLowerCase();
    if (!txt || txt.length > 140) continue;
    for (const p of phrases) {
      if (txt.includes(p)) return true;
    }
  }
  return false;
}"""


async def wait_idle(page, quiet_ms=3000, timeout_s=300, busy_words=None):
    """Wait until UI progress indicators and busy status banners settle.
    Lesson learned: NEVER download assets before generation actually finishes —
    you'll grab stale content instead of the fresh generation."""
    phrases = [w.lower() for w in (busy_words if busy_words is not None else DEFAULT_BUSY_PHRASES)]
    t0 = time.time()
    quiet_since = None
    while time.time() - t0 < timeout_s:
        busy = await page.evaluate(BUSY_CHECK_JS, phrases)
        if not busy:
            if quiet_since is None:
                quiet_since = time.time()
            elif (time.time() - quiet_since) * 1000 >= quiet_ms:
                return True
        else:
            quiet_since = None
        await page.wait_for_timeout(1000)
    return False


async def extract_dna(page, business_url):
    """Business DNA flow: paste your business URL -> submit -> wait -> dump result text."""
    await page.goto(APP_URL, wait_until="domcontentloaded")
    await page.wait_for_timeout(2500)
    await fill_first_input(page, business_url)
    await page.keyboard.press("Enter")
    ok = await wait_idle(page, timeout_s=420)
    body = await _body_text(page)
    return {"done": ok, "url": page.url, "body": body[:6000], "screenshot": await shot(page, "dna")}


FETCH_IN_PAGE_JS = """async (url) => {
  const resp = await fetch(url, { credentials: 'include' });
  if (!resp.ok) {
    return { ok: false, status: resp.status, contentType: resp.headers.get('content-type') || '' };
  }
  const buf = await resp.arrayBuffer();
  const bytes = new Uint8Array(buf);
  let binary = '';
  const chunk = 0x8000;
  for (let i = 0; i < bytes.length; i += chunk) {
    binary += String.fromCharCode(...bytes.subarray(i, i + chunk));
  }
  return {
    ok: true,
    status: resp.status,
    contentType: resp.headers.get('content-type') || '',
    b64: btoa(binary),
  };
}"""


def _decode_data_url(src: str) -> tuple[bytes, str]:
    header, _, payload = src.partition(",")
    if not payload:
        raise ValueError("Malformed data URL")
    meta = header[5:]  # strip "data:"
    is_b64 = ";base64" in meta.lower()
    mime = meta.split(";")[0].strip().lower() or "image/png"
    raw = base64.b64decode(payload) if is_b64 else payload.encode("utf-8")
    return raw, mime


async def _fetch_image_bytes(page, src: str) -> tuple[bytes, str]:
    if src.startswith("data:"):
        return _decode_data_url(src)
    if src.startswith("blob:"):
        res = await page.evaluate(FETCH_IN_PAGE_JS, src)
        if not res.get("ok"):
            raise RuntimeError(f"in-page blob fetch HTTP {res.get('status')}")
        return base64.b64decode(res["b64"]), res.get("contentType", "")
    if src.startswith(("http://", "https://")):
        resp = await page.request.get(src)
        if resp.ok:
            return await resp.body(), resp.headers.get("content-type", "")
        # Fallback to in-page fetch (preserves Referer / browser CORS credentials)
        res = await page.evaluate(FETCH_IN_PAGE_JS, src)
        if res.get("ok"):
            return base64.b64decode(res["b64"]), res.get("contentType", "")
        raise RuntimeError(f"HTTP {resp.status}")
    raise RuntimeError(f"Unsupported image URL scheme: {src[:30]}")


async def download_images(page, out_dir, min_px=200):
    """Download all large visible images (generated assets) to out_dir."""
    out = Path(out_dir)
    out.mkdir(parents=True, exist_ok=True)
    imgs = await page.evaluate("""(minPx) => Array.from(document.images)
        .filter(i => i.naturalWidth >= minPx && i.naturalHeight >= minPx)
        .map(i => i.currentSrc || i.src)""", min_px)
    saved = []
    errors = []
    seen_urls = set()
    seen_hashes = set()
    idx = 0
    for src in imgs:
        if not src or src in seen_urls:
            continue
        seen_urls.add(src)
        try:
            raw, content_type = await _fetch_image_bytes(page, src)
            digest = hashlib.sha256(raw).hexdigest()
            if digest in seen_hashes:
                continue
            seen_hashes.add(digest)
            ext = _ext_for_content_type(content_type)
            path = out / f"asset-{idx:02d}-{digest[:8]}{ext}"
            path.write_bytes(raw)
            saved.append(str(path))
            idx += 1
        except Exception as e:
            errors.append(f"FAIL {src[:80]}: {e}")
    return {"count": len(saved), "files": saved, "errors": errors}


def _require_arg(ap: argparse.ArgumentParser, args, name: str):
    val = getattr(args, name)
    if val is None:
        ap.error(f"--{name} is required for command '{args.cmd}'")
    return val


async def main():
    ap = argparse.ArgumentParser()
    ap.add_argument(
        "cmd",
        choices=[
            "status", "snapshot", "shot", "goto", "click", "fill",
            "type", "js", "dna", "download", "wait", "key", "upload",
        ],
    )
    ap.add_argument("--file", default=None)
    ap.add_argument("--url", default=None)
    ap.add_argument("--text", default=None)
    ap.add_argument("--sel", default=None)
    ap.add_argument("--value", default=None)
    ap.add_argument("--expr", default=None)
    ap.add_argument("--out", default=str(TOOL_DIR / "downloads"))
    ap.add_argument("--timeout", type=int, default=300)
    args = ap.parse_args()

    # Validate required flags before opening CDP
    if args.cmd == "goto":
        url = validate_pomelli_url(_require_arg(ap, args, "url"))
    elif args.cmd == "click":
        text = _require_arg(ap, args, "text")
    elif args.cmd == "fill":
        value = _require_arg(ap, args, "value")
    elif args.cmd in ("type", "key"):
        text = _require_arg(ap, args, "text")
    elif args.cmd == "js":
        expr = _require_arg(ap, args, "expr")
    elif args.cmd == "dna":
        url = _require_arg(ap, args, "url")
    elif args.cmd == "upload":
        text = _require_arg(ap, args, "text")
        file_path = _require_arg(ap, args, "file")

    async with async_playwright() as p:
        browser, page = await attach(p)
        if args.cmd == "status":
            r = await status(page)
        elif args.cmd == "snapshot":
            r = await snapshot(page)
        elif args.cmd == "shot":
            r = {"screenshot": await shot(page)}
        elif args.cmd == "goto":
            await page.goto(url, wait_until="domcontentloaded")
            await page.wait_for_timeout(2000)
            r = {"url": page.url, "screenshot": await shot(page, "goto")}
        elif args.cmd == "click":
            r = await click_text(page, text)
            r["screenshot"] = await shot(page, "click")
        elif args.cmd == "fill":
            r = await fill_first_input(page, value, args.sel)
        elif args.cmd == "type":
            await page.keyboard.type(text, delay=20)
            r = {"typed": text[:60]}
        elif args.cmd == "key":
            await page.keyboard.press(text)
            r = {"pressed": text}
        elif args.cmd == "js":
            r = {"result": await page.evaluate(expr)}
        elif args.cmd == "dna":
            r = await extract_dna(page, url)
        elif args.cmd == "download":
            r = await download_images(page, args.out)
        elif args.cmd == "upload":
            r = await upload_via(page, text, file_path)
            r["screenshot"] = await shot(page, "upload")
        elif args.cmd == "wait":
            r = {
                "idle": await wait_idle(page, timeout_s=args.timeout),
                "screenshot": await shot(page, "wait"),
            }
        print(json.dumps(r, ensure_ascii=False, indent=2))
        # CDP attach: do NOT close the browser — it's the user's window.


if __name__ == "__main__":
    asyncio.run(main())
