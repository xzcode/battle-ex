#!/usr/bin/env python3
"""Check pinned downloader behavior without downloading game files."""
import hashlib
import importlib.util
import io
import pathlib
import tempfile
import unittest
import urllib.error
import urllib.parse
from unittest.mock import patch

HERE = pathlib.Path(__file__).resolve().parent
spec = importlib.util.spec_from_file_location("ra1_installer", HERE / "install-ci-ra1.py")
installer = importlib.util.module_from_spec(spec)
spec.loader.exec_module(installer)
PAYLOAD = b"known test payload"
DIGEST = hashlib.sha256(PAYLOAD).hexdigest()
URL = installer.EXTRACTOR[0]

class DownloadTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.dest = pathlib.Path(self.temp.name) / "asset.zip"
        self.spec = (URL, DIGEST, 64)

    def error(self, code):
        return urllib.error.HTTPError("https://example.invalid/signed?private=redacted",
                                      code, "test error", {}, io.BytesIO())

    def test_expired_signed_redirect_restarts_at_original_origin(self):
        with patch.object(installer.urllib.request, "urlopen",
                          side_effect=[self.error(618), io.BytesIO(PAYLOAD)]) as fetch, \
             patch.object(installer.time, "sleep") as sleep:
            installer.download(self.spec, self.dest)
        self.assertEqual(self.dest.read_bytes(), PAYLOAD)
        self.assertEqual(fetch.call_count, 2)
        sleep.assert_called_once_with(1)
        requests = [c.args[0] for c in fetch.call_args_list]
        self.assertNotEqual(requests[0].full_url, requests[1].full_url)
        for request in requests:
            parts = urllib.parse.urlsplit(request.full_url)
            original = urllib.parse.urlsplit(URL)
            self.assertEqual((parts.scheme, parts.netloc, parts.path),
                             (original.scheme, original.netloc, original.path))
            self.assertEqual(len(urllib.parse.parse_qs(parts.query)["ci_download"][0]), 16)
            self.assertIn("no-cache", request.headers["Cache-control"])

    def test_retry_is_bounded(self):
        with patch.object(installer.urllib.request, "urlopen",
                          side_effect=[self.error(618) for _ in range(4)]) as fetch, \
             patch.object(installer.time, "sleep") as sleep:
            with self.assertRaisesRegex(RuntimeError, "four attempts") as caught:
                installer.download(self.spec, self.dest)
        self.assertEqual(fetch.call_count, 4)
        self.assertEqual([c.args[0] for c in sleep.call_args_list], [1, 2, 4])
        self.assertNotIn("signed?", str(caught.exception))
        self.assertFalse(self.dest.exists())

    def test_wrong_digest_or_oversized_data_never_retried_or_written(self):
        for data in (b"corrupt", b"x" * 65):
            with patch.object(installer.urllib.request, "urlopen",
                              return_value=io.BytesIO(data)) as fetch:
                with self.assertRaisesRegex(RuntimeError, "digest mismatch"):
                    installer.download(self.spec, self.dest)
            fetch.assert_called_once()
            self.assertFalse(self.dest.exists())

    def test_not_found_does_not_retry(self):
        with patch.object(installer.urllib.request, "urlopen",
                          side_effect=self.error(404)) as fetch:
            with self.assertRaisesRegex(RuntimeError, "HTTP 404"):
                installer.download(self.spec, self.dest)
        fetch.assert_called_once()
        self.assertFalse(self.dest.exists())

    def test_game_origin_is_not_modified(self):
        with patch.object(installer.urllib.request, "urlopen",
                          return_value=io.BytesIO(PAYLOAD)) as fetch:
            installer.download((installer.PACKAGE[0], DIGEST, 64), self.dest)
        self.assertEqual(fetch.call_args.args[0].full_url, installer.PACKAGE[0])

if __name__ == "__main__":
    unittest.main()
