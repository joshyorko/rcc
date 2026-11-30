#!/usr/bin/env python3
"""Qualify the real Robocorp Browser/Playwright repair in disposable Linux hosts.

All downloads must be prepared beforehand. Containers have no network and only
task scratch is writable. Removing a library affects their disposable rootfs.
"""
import argparse
import json
import os
from pathlib import Path
import shutil
import subprocess
import uuid

from profile_package_providers import prepare_profile_channel, sha


PROBE = '''import json, os, sys
from pathlib import Path
import playwright
from robocorp import browser
from robocorp.tasks import task

def check():
    browser.configure(headless=True)
    page = browser.page()
    page.set_content("<title>RCC native runtime</title><p>working</p>")
    assert page.title() == "RCC native runtime"
    node = (Path(playwright.__file__).parent / 'driver/node').resolve()
    drivers = []
    for proc in Path('/proc').glob('[0-9]*'):
        try:
            if (proc / 'exe').resolve(strict=True) == node:
                drivers.append(proc)
        except (OSError, RuntimeError):
            pass
    assert len(drivers) == 1, drivers
    maps = (drivers[0] / 'maps').read_text()
    resolved = sorted({line.split()[-1] for line in maps.splitlines() if "libatomic.so" in line})
    assert len(resolved) == 1, resolved
    owned = Path(playwright.__file__).parent / "driver/lib/libatomic.so.1"
    if os.environ.get("EXPECT_OWNED") == "1":
        assert Path(resolved[0]).resolve() == owned.resolve(strict=True), resolved
        assert owned.resolve().is_relative_to(Path(sys.prefix).resolve()), owned
    else:
        assert not Path(resolved[0]).is_relative_to(Path(sys.prefix)), resolved
    print("REAL_BROWSER_OK " + json.dumps({"library": resolved[0], "python": sys.executable}))

@task
def native_browser():
    check()
'''

RESTORE_PROBE = '''import os, sys
from pathlib import Path
import playwright
from playwright.sync_api import sync_playwright
os.environ['PLAYWRIGHT_BROWSERS_PATH'] = '/ms-playwright'
with sync_playwright() as pw:
    browser = pw.chromium.launch(headless=True)
    page = browser.new_page()
    page.set_content('<title>Restored native runtime</title>')
    assert page.title() == 'Restored native runtime'
    node = (Path(playwright.__file__).parent / 'driver/node').resolve()
    drivers = []
    for proc in Path('/proc').glob('[0-9]*'):
        try:
            if (proc / 'exe').resolve(strict=True) == node:
                drivers.append(proc)
        except (OSError, RuntimeError):
            pass
    assert len(drivers) == 1, drivers
    maps = (drivers[0] / 'maps').read_text()
    owned = Path(playwright.__file__).parent / 'driver/lib/libatomic.so.1'
    assert owned.resolve().is_relative_to(Path(sys.prefix).resolve())
    resolved = {line.split()[-1] for line in maps.splitlines() if 'libatomic.so' in line}
    assert resolved == {str(owned.resolve(strict=True))}, resolved
    browser.close()
'''


def execute(args, root, home, absent, owned, label, argv, timeout=900):
    env = dict(ROBOCORP_HOME=str(home), HOME=str(home), TMPDIR=str(root),
               PIP_NO_INDEX="1", UV_NO_INDEX="1", EXPECT_OWNED=str(int(owned)),
               RCC_ENDPOINT_PYPI=(home / "wheels").as_uri() + "/")
    container = "rcc-native-" + uuid.uuid4().hex
    command = ["docker", "run", "--name", container, "--rm", "--network=none", "--shm-size=256m",
               "-v", f"{args.scratch_parent}:{args.scratch_parent}",
               "-v", f"{args.rcc}:{args.rcc}:ro",
               "-v", f"{args.repo}:{args.repo}:ro", "-w", str(root)]
    for key, value in env.items():
        command += ["--env", f"{key}={value}"]
    # All rootfs edits happen inside --rm containers, never on the workstation.
    bootstrap = ""
    if absent:
        bootstrap = "rm -f /usr/lib/x86_64-linux-gnu/libatomic.so* /lib/x86_64-linux-gnu/libatomic.so*; "
    bootstrap += 'exec setpriv --reuid="$1" --regid="$2" --clear-groups "${@:3}"'
    # Bash is used explicitly for positional-array slicing.
    command += ["--entrypoint", "/bin/bash", args.image, "-c", bootstrap,
                "native-test", str(os.getuid()), str(os.getgid()), *map(str, argv)]
    try:
        result = subprocess.run(command, capture_output=True, text=True, timeout=timeout)
    finally:
        cleanup = subprocess.run(["docker", "rm", "--force", container],
                                 capture_output=True, text=True, timeout=30)
        if cleanup.returncode and not any(message in cleanup.stderr.lower() for message in
                                         ("no such container", "no such object", "already in progress")):
            raise RuntimeError(f"failed to remove test container {container}: {cleanup.stderr}")
    (root / (label + ".stdout")).write_text(result.stdout)
    (root / (label + ".stderr")).write_text(result.stderr)
    return result


def require(result):
    if result.returncode:
        raise RuntimeError(result.stdout[-4000:] + "\n" + result.stderr[-8000:])
    return result


def qualify(args, provider, fixed):
    root = args.scratch_parent / f"real-{provider}-{'fixed' if fixed else 'baseline'}"
    root.mkdir()
    home = root / "home"
    home.mkdir()
    (home / ".robocorp").mkdir()
    (home / ".robocorp/playwright").symlink_to("/ms-playwright", target_is_directory=True)
    channel, records = prepare_profile_channel(home, args.cache, "linux-64")
    # Match the existing pip-free mixed-provider qualification: Python belongs
    # to Conda, all Python distributions belong to uv. Do not let an injected
    # pip dependency create a separate packaging-version ownership conflict.
    for kind in ("packages", "packages.conda"):
        for record in records["linux-64"][kind].values():
            if record["name"] == "python":
                record["depends"] = [dep for dep in record["depends"] if dep.split()[0] != "pip"]
    (channel / "linux-64/repodata.json").write_text(json.dumps(records["linux-64"]))
    (home / "micromambarc").write_text("add_pip_as_python_dependency: false\n")
    wheels = home / "wheels"
    wheels.mkdir()
    for wheel in args.wheels.glob("*.whl"):
        if fixed and wheel.name.startswith("playwright-"):
            continue
        try:
            os.link(wheel, wheels / wheel.name)
        except OSError:
            shutil.copyfile(wheel, wheels / wheel.name)
    if fixed:
        shutil.copyfile(args.fixed_wheel, wheels / args.fixed_wheel.name)
    manifest = root / "conda.yaml"
    manifest.write_text("dependencies: rcc-provider-plan-v1\nrcc:\n  schema-version: 1\n  layers:\n"
                        f"    - provider: {provider}\n      channels: [local]\n      packages: [python=3.12.15]\n"
                        "    - provider: uv\n      packages: [robocorp-browser==2.4.0]\n"
                        "rccPostInstall: [python -m robocorp.browser install chromium]\n")
    project = root / "project"
    project.mkdir()
    probe = project / "task.py"
    probe.write_text(PROBE)
    robot = project / "robot.yaml"
    robot.write_text('tasks:\n  Browser:\n    shell: python -m robocorp.tasks run task.py\n'
                     'environmentConfigs: [../conda.yaml]\nartifactsDir: output\n')
    variables = [args.rcc, "holotree", "variables", manifest, "--json", "--no-retry-build"]
    cold = execute(args, root, home, True, fixed, "cold-absent", variables)
    if not fixed:
        assert cold.returncode and "libatomic.so.1" in cold.stderr, cold.stderr
        present = require(execute(args, root, home, False, False, "host-present", variables))
        activation = {v["key"]: v["value"] for v in json.loads(present.stdout)}
        # The native dependency really was installed by the Conda Python owner.
        assert (Path(activation["CONDA_PREFIX"]) / "lib/libatomic.so.1").exists()
    else:
        require(cold)
    task = [args.rcc, "run", "-r", robot, "-t", "Browser"]
    for absent in (False, True):
        result = execute(args, root, home, absent, fixed, f"task-absent-{absent}", task)
        if absent and not fixed:
            assert result.returncode and "libatomic.so.1" in result.stdout + result.stderr
        else:
            assert "REAL_BROWSER_OK" in require(result).stdout
    require(execute(args, root, home, True, fixed, "warm-no-build", [*variables, "--no-build"]))
    if fixed:
        require(execute(args, root, home, True, True, "warm-task", task))
        require(execute(args, root, home, True, True, "integrity", [args.rcc, "holotree", "check"]))
        artifact_probe = root / "artifact-probe.py"
        # The existing Artifact helper runs this in the acquired interpreter.
        artifact_probe.write_text(RESTORE_PROBE)
        artifact = ["python3", args.repo / "scripts/qualify_provider_artifact.py",
                    "--rcc", args.rcc, "--environment", manifest, "--publisher-home", home,
                    "--wheel-dir", wheels, "--application-probe", artifact_probe,
                    "--scratch-parent", root, "--target", "linux-64"]
        require(execute(args, root, home, True, True, "artifact", artifact))
    print(json.dumps(dict(provider=provider, fixed=fixed, postInstall=True,
                          browserLaunch=True, warmReuse=True, artifact=fixed,
                          rccSHA256=sha(args.rcc), wheelSHA256=sha(args.fixed_wheel) if fixed else None)))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("rcc", "cache", "wheels", "fixed-wheel", "scratch-parent"):
        parser.add_argument("--" + name, type=Path, required=True)
    parser.add_argument("--image", required=True, help="Official matching Playwright Python image digest")
    args = parser.parse_args()
    args.repo = Path(__file__).resolve().parents[1]
    for name in ("rcc", "cache", "wheels", "fixed_wheel", "scratch_parent"):
        setattr(args, name, getattr(args, name).resolve(strict=True))
    for provider in ("micromamba", "rattler"):
        for fixed in (False, True):
            qualify(args, provider, fixed)


if __name__ == "__main__":
    main()
