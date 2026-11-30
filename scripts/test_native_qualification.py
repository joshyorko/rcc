"""Focused, offline regressions for the native qualification helpers."""
import ast
import errno
import os
from pathlib import Path
import shlex
import shutil
import subprocess
import sys
import tempfile
from types import SimpleNamespace
import unittest
from unittest import mock
import uuid

import qualify_native_resolution as native
import qualify_playwright_resolution as browser
import qualify_provider_artifact as artifact


@unittest.skipUnless(sys.platform.startswith("linux"), "Linux qualification helpers")
class NativeQualificationTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)

    @unittest.skipUnless(shutil.which("gcc") and shutil.which("readelf"), "requires GCC and readelf")
    def test_dladdr_reports_library_with_non_pie_compiler_defaults(self):
        compiler = self.root / "tools"
        compiler.mkdir()
        wrapper = compiler / "gcc"
        wrapper.write_text(f'#!/bin/sh\nexec {shlex.quote(shutil.which("gcc"))} -fno-pie -no-pie "$@"\n')
        wrapper.chmod(0o755)
        channel = self.root / "home/channel"
        (channel / "linux-64").mkdir(parents=True)
        records = {"linux-64": {"packages": {}}}
        with mock.patch.dict(os.environ, PATH=str(compiler) + os.pathsep + os.environ["PATH"]):
            _, library, _ = native.fixtures(self.root, channel, records, "linux-64", True)
        prefix = self.root / "prefix"
        (prefix / "bin").mkdir(parents=True)
        (prefix / "lib").mkdir()
        executable = prefix / "bin" / native.PROBE
        shutil.copy2(self.root / native.PROBE, executable)
        shutil.copy2(library, prefix / "lib" / native.SONAME)
        result = subprocess.run([executable], capture_output=True, text=True, check=True)
        self.assertEqual(Path(result.stdout.strip()).resolve(), prefix / "lib" / native.SONAME)

    def test_wheel_staging_copies_across_filesystems(self):
        source = self.root / "input"
        source.mkdir()
        wheel = source / "application-1-py3-none-any.whl"
        wheel.write_bytes(b"local wheel bytes")
        args = SimpleNamespace(scratch_parent=self.root, wheels=source, cache=self.root,
                               rcc=self.root / "rcc")

        def channel(home, cache, target):
            path = home / "channel"
            (path / target).mkdir(parents=True)
            return path, {target: {"packages": {}, "packages.conda": {}}}

        class Staged(Exception):
            pass

        with mock.patch.object(browser, "prepare_profile_channel", channel), \
             mock.patch.object(browser.os, "link", side_effect=OSError(errno.EXDEV, "cross-device")), \
             mock.patch.object(browser, "execute", side_effect=Staged):
            with self.assertRaises(Staged):
                browser.qualify(args, "micromamba", False)
        staged = self.root / "real-micromamba-baseline/home/wheels" / wheel.name
        self.assertEqual(staged.read_bytes(), wheel.read_bytes())
        self.assertFalse(staged.samefile(wheel))

    def test_timeout_removes_only_its_named_container(self):
        args = SimpleNamespace(scratch_parent=self.root, rcc=self.root / "rcc",
                               repo=Path(__file__).parents[1], image="offline-fixture")
        timeout = subprocess.TimeoutExpired("docker", 2)
        with mock.patch.object(browser.subprocess, "run", side_effect=[
            timeout, subprocess.CompletedProcess([], 0, "", "")
        ]) as run:
            with self.assertRaises(subprocess.TimeoutExpired):
                browser.execute(args, self.root, self.root, False, False, "timeout", ["sleep", "60"], timeout=2)
        launched = run.call_args_list[0].args[0]
        name = launched[launched.index("--name") + 1]
        self.assertTrue(name.startswith("rcc-native-"))
        self.assertEqual(run.call_args_list[1].args[0], ["docker", "rm", "--force", name])

    @unittest.skipUnless(os.environ.get("RCC_NATIVE_TEST_IMAGE"), "set an existing Docker image for live timeout coverage")
    def test_live_timeout_does_not_leave_container_running(self):
        binary = self.root / "rcc"
        binary.touch()
        args = SimpleNamespace(scratch_parent=self.root, rcc=binary,
                               repo=Path(__file__).resolve().parents[1], image=os.environ["RCC_NATIVE_TEST_IMAGE"])
        identity = uuid.uuid4()
        with mock.patch.object(browser.uuid, "uuid4", return_value=identity):
            with self.assertRaises(subprocess.TimeoutExpired):
                browser.execute(args, self.root, self.root, False, False, "live-timeout", ["sleep", "60"], timeout=2)
        result = subprocess.run(["docker", "inspect", "rcc-native-" + identity.hex], capture_output=True, text=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("no such", result.stderr.lower())
        result = browser.execute(args, self.root, self.root, False, False, "live-success", ["true"], timeout=10)
        self.assertEqual(result.returncode, 0)

    def test_application_and_native_probes_run_separately_and_together(self):
        prefix = self.root / "prefix"
        (prefix / "bin").mkdir(parents=True)
        (prefix / "lib").mkdir()
        library = prefix / "lib/receipt.so"
        library.touch()
        executable = prefix / "bin/native-probe"
        executable.write_text(f"#!/bin/sh\nprintf '%s\\n' {shlex.quote(str(library))}\n")
        executable.chmod(0o755)
        application = self.root / "application.py"
        application.write_text("print('application executed') # no trailing newline")
        for app, shared in [(None, "native-probe"), (application, None), (application, "native-probe")]:
            with self.subTest(application=bool(app), native=bool(shared)):
                marker = self.root / "executed"
                marker.unlink(missing_ok=True)
                args = SimpleNamespace(wheel_dir=None, application_probe=app, native_probe=shared)
                probe = artifact.execution_probe(args, str(prefix), marker)
                subprocess.run([sys.executable, "-c", probe], capture_output=True, text=True, check=True)
                self.assertTrue(marker.is_file())

    @unittest.skipUnless(os.environ.get("RCC_PLAYWRIGHT_UPSTREAM_SETUP"), "provide the pinned upstream setup.py for patch coverage")
    def test_patch_compiles_and_places_repair_inside_build_wheel(self):
        source = Path(os.environ["RCC_PLAYWRIGHT_UPSTREAM_SETUP"])
        shutil.copyfile(source, self.root / "setup.py")
        patch = Path(__file__).resolve().parents[1] / "contrib/playwright-python/setup.patch"
        subprocess.run(["git", "apply", "--unidiff-zero", str(patch)], cwd=self.root, check=True)
        text = (self.root / "setup.py").read_text()
        compile(text, "patched setup.py", "exec")
        tree = ast.parse(text)
        cls = next(n for n in tree.body if isinstance(n, ast.ClassDef) and n.name == "PlaywrightBDistWheelCommand")
        methods = {n.name: n for n in cls.body if isinstance(n, ast.FunctionDef)}
        repair = "scripts/repair_linux_wheel.py"
        self.assertIn(repair, ast.unparse(methods["_build_wheel"]))
        self.assertNotIn(repair, ast.unparse(methods["_download_and_extract_local_driver"]))


if __name__ == "__main__":
    unittest.main()
