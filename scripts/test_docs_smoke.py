"""Offline checks for release download admission."""

import hashlib
import tempfile
import unittest
from pathlib import Path

from scripts.docs_smoke import install_verified


class DocsSmokeTests(unittest.TestCase):
    def test_download_admission_preserves_existing_install_on_invalid_content(self):
        payload = b"verified executable"
        digest = "sha256:" + hashlib.sha256(payload).hexdigest()
        with tempfile.TemporaryDirectory() as tmp:
            destination = Path(tmp) / "rcc"
            destination.write_bytes(b"existing")
            for content, expected in ((b"corrupt", digest), (payload, "")):
                with self.subTest(expected=expected):
                    with self.assertRaises(RuntimeError):
                        install_verified(content, expected, destination)
                    self.assertEqual(destination.read_bytes(), b"existing")
                    self.assertFalse(destination.with_suffix(".tmp").exists())
            install_verified(payload, digest, destination)
            self.assertEqual(destination.read_bytes(), payload)
            self.assertTrue(destination.stat().st_mode & 0o111)
            self.assertFalse(destination.with_suffix(".tmp").exists())


if __name__ == "__main__":
    unittest.main()
