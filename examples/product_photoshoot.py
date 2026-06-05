#!/usr/bin/env python3
"""End-to-end example: generate a product photoshoot from a Business DNA asset.

Pomelli's Photoshoot takes a real product photo and renders it into professional
shot templates (flat-lay, model, lifestyle) — far better brand fidelity than
letting the model invent your product.

Usage:
  python examples/product_photoshoot.py <dna_asset_index> <out_dir> [story|square|feed]

Notes:
- The whole flow runs in ONE CDP session: Pomelli's dropdowns close if you
  reconnect between steps.
- The product picker shows "Catalog" products and "Assets from Business DNA".
  This script picks a DNA asset by grid index (0-based). Use the snapshot/js
  commands of pomelli_driver.py to see what's in your grid first.
"""
import asyncio, json, sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).parent.parent))
from playwright.async_api import async_playwright
import pomelli_driver as d

ASPECT = {"story": "Story (9:16)", "square": "Square (1:1)", "feed": "Feed (4:5)"}


async def run(asset_idx, out_dir, aspect="square"):
    async with async_playwright() as p:
        browser, page = await d.attach(p)
        await page.goto("https://labs.google.com/pomelli/photoshoot", wait_until="domcontentloaded")
        await page.wait_for_timeout(3000)
        await d.click_text(page, "Create a product photoshoot")
        await page.wait_for_timeout(2000)

        # product picker: Business DNA assets grid
        await d.click_text(page, "Select Image")
        await page.wait_for_timeout(2500)
        picked = await page.evaluate("""(idx) => {
            const imgs = Array.from(document.images).filter(i => {
                const r = i.getBoundingClientRect();
                return r.width > 80 && r.y > 200;
            });
            if (!imgs[idx]) return null;
            imgs[idx].click();
            return imgs[idx].src.slice(-40);
        }""", asset_idx)
        if picked is None:
            raise RuntimeError(f"No DNA asset at index {asset_idx}")
        await page.wait_for_timeout(800)
        await d.click_text(page, "Looks Good")
        await page.wait_for_timeout(2000)

        # aspect ratio (same session — dropdowns close across reconnects)
        try:
            await d.click_text(page, "(9:16)")
            await page.wait_for_timeout(600)
            await d.click_text(page, ASPECT[aspect])
            await page.wait_for_timeout(600)
        except Exception as e:
            print(f"aspect skip: {e}", file=sys.stderr)

        # wait for templates, generate, wait for renders
        await d.wait_idle(page, timeout_s=120)
        try:
            await d.click_text(page, "Generate Photoshoot")
        except Exception:
            pass  # some flows auto-generate once templates load
        await page.wait_for_timeout(5000)
        await d.wait_idle(page, timeout_s=420,
                          busy_words=("generating", "creating", "analyzing", "loading", "building", "may take a few minutes"))
        body = await page.evaluate("() => document.body.innerText")
        r = await d.download_images(page, out_dir)
        return {"asset": picked, "saved": r["count"], "failed_flag": "failed" in body.lower()}


if __name__ == "__main__":
    idx = int(sys.argv[1])
    out = sys.argv[2] if len(sys.argv) > 2 else "./out"
    aspect = sys.argv[3] if len(sys.argv) > 3 else "square"
    print(json.dumps(asyncio.run(run(idx, out, aspect)), ensure_ascii=False, indent=2))
