#!/usr/bin/env python3
"""End-to-end example: create a Pomelli campaign from a text brief, wait, download assets.

Usage:
  python examples/create_campaign.py "Lead generation campaign for ... Call to action: ..." ./out
"""
import asyncio, json, sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).parent.parent))
from playwright.async_api import async_playwright
import pomelli_driver as d


async def run(brief, out_dir):
    async with async_playwright() as p:
        browser, page = await d.attach(p)

        # 1. New campaign: fill the prompt and generate the brief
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

        # 2. Confirm the brief → campaign page
        await page.wait_for_timeout(1000)
        await d.click_text(page, "Confirm")
        try:
            await page.wait_for_url("**/campaigns/**", timeout=240_000)
        except Exception:
            pass
        campaign_url = page.url
        print(f"Campaign created: {campaign_url}")

        # 3. Creatives render server-side for a few minutes — wait, scroll, then download
        await d.wait_idle(page, timeout_s=420)
        for _ in range(6):
            await page.mouse.wheel(0, 900)
            await page.wait_for_timeout(700)
        await d.wait_idle(page, timeout_s=120)

        body = await page.evaluate("() => document.body.innerText")
        if "failed" in body.lower():
            print("WARNING: Pomelli reported a failed creative (high demand). Re-create or use 'Add Creative'.")

        r = await d.download_images(page, out_dir)
        print(json.dumps({"campaign": campaign_url, "assets_saved": r["count"]}, indent=2))


if __name__ == "__main__":
    brief, out = sys.argv[1], (sys.argv[2] if len(sys.argv) > 2 else "./out")
    asyncio.run(run(brief, out))
