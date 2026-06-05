#!/usr/bin/env python3
"""
pomelli_driver.py — CDP driver for Pomelli (Google Labs).

Pomelli (https://labs.google.com/pomelli) has no public API. This driver
automates YOUR OWN logged-in browser session via Playwright + Chrome DevTools
Protocol (CDP) attach. It never handles your credentials: you log in once in
a visible Chrome window, and the session persists in that Chrome profile.

One-time setup (the only human step):
  1. Launch Chrome with a dedicated profile and the CDP port open:

     Windows (PowerShell):
       Start-Process "chrome.exe" -ArgumentList '--remote-debugging-port=9222',
         '--user-data-dir=C:\\pomelli-chrome-profile','https://labs.google.com/pomelli'

     macOS / Linux:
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
  python pomelli_driver.py js --expr "<js expression>"
  python pomelli_driver.py dna --url https://your-business.com   # extract Business DNA
  python pomelli_driver.py wait [--timeout 300]   # wait until generation finishes
  python pomelli_driver.py download --out <dir>   # download visible generated images

Environment:
  POMELLI_CDP_URL   CDP endpoint (default: http://localhost:9222)
"""
import asyncio, argparse, json, os, time, re
from pathlib import Path
from playwright.async_api import async_playwright

CDP = os.environ.get("POMELLI_CDP_URL", "http://localhost:9222")
TOOL_DIR = Path(__file__).parent
DEBUG = TOOL_DIR / ".debug"
DEBUG.mkdir(exist_ok=True)
APP_URL = "https://labs.google.com/pomelli"


async def attach(p):
    """Connect to the Chrome CDP endpoint and return (browser, page) on the Pomelli tab."""
    browser = await p.chromium.connect_over_cdp(CDP)
    if not browser.contexts:
        raise RuntimeError("Chrome CDP has no contexts — is the window closed?")
    ctx = browser.contexts[0]
    page = None
    for pg in ctx.pages:
        if "pomelli" in pg.url.lower():
            page = pg
            break
    if page is None:
        page = await ctx.new_page()
        await page.goto(APP_URL, wait_until="domcontentloaded")
    await page.bring_to_front()
    return browser, page


async def shot(page, tag="shot"):
    path = DEBUG / f"{tag}-{int(time.time())}.png"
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


async def status(page):
    """Session heuristics: logged in / geo-blocked / ready."""
    await page.wait_for_timeout(1500)
    body = (await page.evaluate("() => document.body.innerText")).lower()
    out = {"url": page.url, "title": await page.title()}
    out["needs_login"] = any(k in body for k in ["sign in", "use your google account"])
    out["geo_blocked"] = any(k in body for k in ["not available in your country", "isn't available", "not yet available"])
    out["ready"] = not out["needs_login"] and not out["geo_blocked"]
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
        loc = page.locator(f"[aria-label*='{text}' i]:visible")
        n = await loc.count()
    if n == 0:
        # fallback 2: JS — any visible element containing the text (clickable cards/divs)
        clicked = await page.evaluate("""(needle) => {
          const lc = needle.toLowerCase();
          const all = Array.from(document.querySelectorAll('*')).filter(el => {
            if (!el.innerText || !el.innerText.toLowerCase().includes(lc)) return false;
            const r = el.getBoundingClientRect();
            if (r.width < 2 || r.height < 2) return false;
            const s = getComputedStyle(el);
            return s.visibility !== 'hidden' && s.display !== 'none';
          });
          if (!all.length) return false;
          // smallest match (most specific), then walk up to a clickable ancestor
          all.sort((a, b) => a.innerText.length - b.innerText.length);
          let el = all[0];
          let target = el;
          for (let i = 0; i < 6 && el; i++, el = el.parentElement) {
            const s = getComputedStyle(el);
            if (s.cursor === 'pointer' || el.onclick || el.getAttribute('role') === 'button') { target = el; break; }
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
    async with page.expect_file_chooser(timeout=15000) as fc_info:
        await click_text(page, click_target)
    fc = await fc_info.value
    await fc.set_files(file_path)
    await page.wait_for_timeout(1500)
    return {"uploaded": file_path, "via": click_target}


async def fill_first_input(page, value, selector=None):
    """Fill the first visible input/textarea/contenteditable (or a given selector)."""
    sel = selector or "input:visible, textarea:visible, [contenteditable=true]:visible, [role=textbox]:visible"
    loc = page.locator(sel).first
    await loc.click()
    try:
        await loc.fill(value)
    except Exception:
        # contenteditable doesn't always support fill() → type instead
        await page.keyboard.press("Control+a")
        await page.keyboard.type(value, delay=20)
    return {"filled": value[:60]}


async def wait_idle(page, quiet_ms=3000, timeout_s=300, busy_words=("generating", "creating", "analyzing", "loading", "building")):
    """Wait until 'working' words disappear from the page body.
    Lesson learned: NEVER download assets before generation actually finishes —
    you'll grab stale content instead of the fresh generation."""
    t0 = time.time()
    quiet_since = None
    while time.time() - t0 < timeout_s:
        body = (await page.evaluate("() => document.body.innerText")).lower()
        busy = any(w in body for w in busy_words)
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
    """Business DNA flow: paste your business URL → submit → wait → dump result text."""
    await page.goto(APP_URL, wait_until="domcontentloaded")
    await page.wait_for_timeout(2500)
    await fill_first_input(page, business_url)
    await page.keyboard.press("Enter")
    ok = await wait_idle(page, timeout_s=420)
    body = await page.evaluate("() => document.body.innerText")
    return {"done": ok, "url": page.url, "body": body[:6000], "screenshot": await shot(page, "dna")}


async def download_images(page, out_dir, min_px=200):
    """Download all large visible images (generated assets) to out_dir."""
    out = Path(out_dir)
    out.mkdir(parents=True, exist_ok=True)
    imgs = await page.evaluate("""(minPx) => Array.from(document.images)
        .filter(i => i.naturalWidth >= minPx && i.naturalHeight >= minPx)
        .map(i => i.currentSrc || i.src)""", min_px)
    saved = []
    seen = set()
    for i, src in enumerate(imgs):
        key = src.split("?")[0][-80:]
        if key in seen or not src.startswith("http"):
            continue
        seen.add(key)
        try:
            resp = await page.request.get(src)
            if resp.ok:
                ext = ".png" if "png" in (resp.headers.get("content-type", "")) else ".jpg"
                path = out / f"asset-{i:02d}{ext}"
                path.write_bytes(await resp.body())
                saved.append(str(path))
        except Exception as e:
            saved.append(f"FAIL {src[:60]}: {e}")
    return {"count": len([s for s in saved if not s.startswith('FAIL')]), "files": saved}


async def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("cmd", choices=["status", "snapshot", "shot", "goto", "click", "fill", "type", "js", "dna", "download", "wait", "key", "upload"])
    ap.add_argument("--file", default=None)
    ap.add_argument("--url", default=None)
    ap.add_argument("--text", default=None)
    ap.add_argument("--sel", default=None)
    ap.add_argument("--value", default=None)
    ap.add_argument("--expr", default=None)
    ap.add_argument("--out", default=str(TOOL_DIR / "downloads"))
    ap.add_argument("--timeout", type=int, default=300)
    args = ap.parse_args()

    async with async_playwright() as p:
        browser, page = await attach(p)
        if args.cmd == "status":
            r = await status(page)
        elif args.cmd == "snapshot":
            r = await snapshot(page)
        elif args.cmd == "shot":
            r = {"screenshot": await shot(page)}
        elif args.cmd == "goto":
            await page.goto(args.url, wait_until="domcontentloaded")
            await page.wait_for_timeout(2000)
            r = {"url": page.url, "screenshot": await shot(page, "goto")}
        elif args.cmd == "click":
            r = await click_text(page, args.text)
            r["screenshot"] = await shot(page, "click")
        elif args.cmd == "fill":
            r = await fill_first_input(page, args.value, args.sel)
        elif args.cmd == "type":
            await page.keyboard.type(args.text, delay=20)
            r = {"typed": args.text[:60]}
        elif args.cmd == "key":
            await page.keyboard.press(args.text)
            r = {"pressed": args.text}
        elif args.cmd == "js":
            r = {"result": await page.evaluate(args.expr)}
        elif args.cmd == "dna":
            r = await extract_dna(page, args.url)
        elif args.cmd == "download":
            r = await download_images(page, args.out)
        elif args.cmd == "upload":
            r = await upload_via(page, args.text, args.file)
            r["screenshot"] = await shot(page, "upload")
        elif args.cmd == "wait":
            r = {"idle": await wait_idle(page, timeout_s=args.timeout),
                 "screenshot": await shot(page, "wait")}
        print(json.dumps(r, ensure_ascii=False, indent=2))
        # CDP attach: do NOT close the browser — it's the user's window.

if __name__ == "__main__":
    asyncio.run(main())
