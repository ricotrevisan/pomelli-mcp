import asyncio
import base64
import json
import os
import sys
import tempfile
import unittest
from pathlib import Path
from unittest.mock import AsyncMock, MagicMock, patch

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT))

import pomelli_driver as d
import pomelli_mcp as m


class UrlAndStatusTests(unittest.IsolatedAsyncioTestCase):
    def test_is_pomelli_url(self):
        self.assertTrue(d.is_pomelli_url("https://labs.google.com/pomelli"))
        self.assertTrue(d.is_pomelli_url("https://labs.google.com/pomelli/"))
        self.assertTrue(d.is_pomelli_url("https://labs.google.com/pomelli/campaigns/abc"))
        self.assertTrue(d.is_pomelli_url("https://labs.google/pomelli/photoshoot"))
        # Must NOT match unrelated tabs or lookalike paths
        self.assertFalse(d.is_pomelli_url("https://github.com/nicocuenkbermeo/pomelli-mcp"))
        self.assertFalse(d.is_pomelli_url("https://labs.google.com/pomelli-evil"))
        self.assertFalse(d.is_pomelli_url("https://mail.google.com/mail/u/0/"))
        self.assertFalse(d.is_pomelli_url("file:///etc/passwd"))

    def test_validate_pomelli_url(self):
        self.assertEqual(
            d.validate_pomelli_url("https://labs.google.com/pomelli/campaigns/1", allow_any=False),
            "https://labs.google.com/pomelli/campaigns/1",
        )
        for bad in [
            "https://mail.google.com",
            "https://myaccount.google.com",
            "http://labs.google.com/pomelli",
            "file:///etc/passwd",
            "javascript:alert(1)",
        ]:
            with self.assertRaises(ValueError):
                d.validate_pomelli_url(bad, allow_any=False)
        self.assertEqual(
            d.validate_pomelli_url("https://example.com", allow_any=True),
            "https://example.com",
        )
        with self.assertRaises(ValueError):
            d.validate_pomelli_url("file:///etc/passwd", allow_any=True)

    async def test_status_detects_about_page_and_non_english_login(self):
        async def _check(url, body_text):
            page = MagicMock()
            page.url = url
            page.wait_for_timeout = AsyncMock()
            page.title = AsyncMock(return_value="Test")
            page.evaluate = AsyncMock(return_value=body_text)
            with patch.object(d, "shot", AsyncMock(return_value="/tmp/shot.png")):
                return await d.status(page)

        # Logged-out /about/ landing page
        s1 = await _check("https://labs.google.com/pomelli/about/", "Pomelli\nLet's get started")
        self.assertTrue(s1["needs_login"])
        self.assertFalse(s1["ready"])

        # Non-English Google login redirect
        s2 = await _check("https://accounts.google.com/v3/signin", "Iniciar sesión\nUsa tu cuenta de Google")
        self.assertTrue(s2["needs_login"])
        self.assertFalse(s2["ready"])

        # Unrelated page
        s3 = await _check("https://github.com/nicocuenkbermeo/pomelli-mcp", "README")
        self.assertFalse(s3["on_pomelli"])
        self.assertFalse(s3["ready"])

        # Authenticated Pomelli workspace
        s4 = await _check("https://labs.google.com/pomelli/campaigns", "Create a campaign")
        self.assertTrue(s4["on_pomelli"])
        self.assertFalse(s4["needs_login"])
        self.assertTrue(s4["ready"])


class DriverBehaviorTests(unittest.IsolatedAsyncioTestCase):
    async def test_click_text_handles_quotes_in_aria_selector(self):
        seen_selectors = []

        class FakeLocator:
            def __init__(self, count_val):
                self._count = count_val
                self.first = self

            def filter(self, **_kwargs):
                return self

            async def count(self):
                return self._count

            async def click(self):
                return None

        page = MagicMock()
        page.wait_for_timeout = AsyncMock()

        def locator_side_effect(sel):
            seen_selectors.append(sel)
            # First broad locator misses, second aria-label locator hits
            return FakeLocator(0 if len(seen_selectors) == 1 else 1)

        page.locator.side_effect = locator_side_effect
        res = await d.click_text(page, "Let's get started")
        self.assertEqual(res["clicked"], "Let's get started")
        self.assertIn('[aria-label*="Let\'s get started" i]:visible', seen_selectors[1])

    async def test_upload_via_validates_missing_file_before_click(self):
        page = MagicMock()
        with self.assertRaises(FileNotFoundError):
            await d.upload_via(page, "Upload", "/nonexistent/path/photo.png")
        page.expect_file_chooser.assert_not_called()

    async def test_fill_first_input_uses_meta_a_on_macos(self):
        loc = MagicMock()
        loc.first = loc
        loc.click = AsyncMock()
        loc.fill = AsyncMock(side_effect=RuntimeError("contenteditable"))

        page = MagicMock()
        page.locator.return_value = loc
        page.keyboard = MagicMock()
        page.keyboard.press = AsyncMock()
        page.keyboard.type = AsyncMock()

        with patch.object(sys, "platform", "darwin"):
            await d.fill_first_input(page, "hello")
        pressed = [call.args[0] for call in page.keyboard.press.call_args_list]
        self.assertEqual(pressed, ["Meta+a", "Backspace"])

    async def test_download_images_query_urls_data_webp_and_errors(self):
        png_b64 = base64.b64encode(b"PNGDATA1").decode()
        data_url = f"data:image/png;base64,{png_b64}"

        page = MagicMock()
        page.evaluate = AsyncMock(
            side_effect=[
                [
                    "https://cdn.example.com/render?id=1",
                    "https://cdn.example.com/render?id=2",
                    data_url,
                    "https://cdn.example.com/forbidden?id=3",
                ],
                # fallback in-page fetch for the 403 URL also fails
                {"ok": False, "status": 403, "contentType": ""},
            ]
        )

        async def fake_get(url):
            resp = MagicMock()
            if "id=1" in url:
                resp.ok = True
                resp.status = 200
                resp.headers = {"content-type": "image/webp"}
                resp.body = AsyncMock(return_value=b"WEBP_BYTES_1")
            elif "id=2" in url:
                resp.ok = True
                resp.status = 200
                resp.headers = {"content-type": "image/avif"}
                resp.body = AsyncMock(return_value=b"AVIF_BYTES_2")
            else:
                resp.ok = False
                resp.status = 403
                resp.headers = {}
            return resp

        page.request = MagicMock()
        page.request.get = AsyncMock(side_effect=fake_get)

        with tempfile.TemporaryDirectory() as tmp:
            res = await d.download_images(page, tmp)
            self.assertEqual(res["count"], 3)
            self.assertEqual(len(res["errors"]), 1)
            self.assertIn("403", res["errors"][0])
            exts = sorted(Path(p).suffix for p in res["files"])
            self.assertEqual(exts, [".avif", ".png", ".webp"])


class McpServerTests(unittest.IsolatedAsyncioTestCase):
    async def test_session_manager_reuses_connection_and_serializes(self):
        mgr = m._SessionManager()
        attach_calls = 0
        active_inside = 0
        max_concurrent = 0

        fake_browser = MagicMock()
        fake_browser.is_connected.return_value = True
        fake_page = MagicMock()
        fake_page.is_closed.return_value = False

        async def fake_attach(_pw):
            nonlocal attach_calls
            attach_calls += 1
            return fake_browser, fake_page

        class FakePwCM:
            async def __aenter__(self):
                return MagicMock()

            async def __aexit__(self, *args):
                return None

        async def slow_op(_page, idx):
            nonlocal active_inside, max_concurrent
            active_inside += 1
            max_concurrent = max(max_concurrent, active_inside)
            await asyncio.sleep(0.05)
            active_inside -= 1
            return idx

        with patch.object(m, "async_playwright", return_value=FakePwCM()), patch.object(
            d, "attach", side_effect=fake_attach
        ):
            results = await asyncio.gather(mgr.run(slow_op, 1), mgr.run(slow_op, 2))
            self.assertEqual(results, [1, 2])
            self.assertEqual(attach_calls, 1)  # Reused same CDP session!
            self.assertEqual(max_concurrent, 1)  # Serialized by asyncio.Lock!
            await mgr.close()

    def test_unsafe_js_disabled_by_default_and_upload_exposed(self):
        tool_names = {t.name for t in m.mcp._tool_manager.list_tools()}
        self.assertIn("pomelli_upload", tool_names)
        self.assertNotIn("pomelli_js", tool_names)


if __name__ == "__main__":
    unittest.main()
