"""Offline tests against the real wheel and compiler-runtime build inputs."""
import argparse
import contextlib
import copy
import io
import json
from pathlib import Path
import shutil
import tempfile
import unittest
import zipfile

from repair_linux_wheel import digest, repair

INPUTS = None


class WheelRepairTests(unittest.TestCase):
    def setUp(self):
        if INPUTS is None:
            self.skipTest("run this script with the documented real-wheel build inputs")
        self.temp = tempfile.TemporaryDirectory(dir=INPUTS.scratch_parent)
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.args = copy.copy(INPUTS)
        self.args.output = self.root / "first"

    def build(self, args):
        with contextlib.redirect_stdout(io.StringIO()):
            return repair(args)

    def test_real_wheel_repair_is_reproducible_and_updates_metadata(self):
        first = self.build(self.args)
        self.args.output = self.root / "second"
        second = self.build(self.args)
        self.assertEqual(digest(first), digest(second))
        with zipfile.ZipFile(first) as wheel:
            with zipfile.ZipFile(INPUTS.wheel) as original:
                for entry in original.infolist():
                    if not entry.is_dir() and not entry.filename.endswith('/RECORD'):
                        mode = (entry.external_attr >> 16) & 0o777
                        if mode:
                            self.assertEqual((wheel.getinfo(entry.filename).external_attr >> 16) & 0o777, mode)
            metadata = wheel.read("playwright-1.65.2.dist-info/WHEEL").decode()
            self.assertIn("Tag: py3-none-manylinux_2_28_x86_64", metadata)
            self.assertNotIn("Tag: py3-none-any", metadata)
            self.assertIn("Root-Is-Purelib: false", metadata)
            self.assertIn("playwright/driver/lib/COPYING.RUNTIME", wheel.namelist())
            self.assertIn("playwright/driver/lib/COPYING3", wheel.namelist())
            runtime = wheel.read("playwright/driver/lib/libatomic.so.1")
            self.assertEqual(len(runtime), (INPUTS.runtime_package / "lib/libatomic.so.1").stat().st_size)
            provenance = json.loads(wheel.read("playwright/driver/lib/provenance.json"))
            self.assertEqual(provenance["sourceWheelSHA256"], INPUTS.wheel_sha256)

    def test_wrong_wheel_digest_is_rejected_before_output(self):
        self.args.wheel_sha256 = "0" * 64
        with self.assertRaisesRegex(ValueError, "wheel digest mismatch"):
            self.build(self.args)
        self.assertFalse(self.args.output.exists())

    def test_modified_runtime_is_rejected_before_output(self):
        package = self.root / "libgcc"
        shutil.copytree(INPUTS.runtime_package, package, symlinks=True)
        record = json.loads((package / "info/repodata_record.json").read_text())
        shutil.copyfile(INPUTS.runtime_package.parent / record["fn"], package.parent / record["fn"])
        library = (package / "lib/libatomic.so.1").resolve(strict=True)
        self.assertTrue(library.is_relative_to(package))
        library.write_bytes(b"corrupted package content")
        self.args.runtime_package = package
        with self.assertRaisesRegex(ValueError, "libatomic differs from package inventory"):
            self.build(self.args)
        self.assertFalse(self.args.output.exists())


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("wheel", "runtime-package", "licenses", "scratch-parent"):
        parser.add_argument("--" + name, type=Path, required=True)
    parser.add_argument("--wheel-sha256", required=True)
    parser.add_argument("--patchelf", required=True)
    INPUTS = parser.parse_args()
    suite = unittest.defaultTestLoader.loadTestsFromTestCase(WheelRepairTests)
    raise SystemExit(not unittest.TextTestRunner(verbosity=2).run(suite).wasSuccessful())
