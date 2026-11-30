"""Offline checks for release download admission and README extraction."""

import hashlib
import tempfile
import unittest
from pathlib import Path

from scripts.docs_smoke import ROOT, install_verified, readme_project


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

    def test_readme_project_contains_executable_python(self):
        files = readme_project((ROOT / "README.md").read_text())
        compile(files["task.py"], "task.py", "exec")
        self.assertIn("python task.py", files["robot.yaml"])


if __name__ == "__main__":
    unittest.main()
