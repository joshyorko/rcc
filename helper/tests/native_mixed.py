"""Qualify mixed native and Python package providers with the native RCC build."""
import argparse
import hashlib
import json
import os
import platform
import subprocess
import sys
import tempfile
from pathlib import Path
import zipfile

sys.path.insert(0, str(Path(__file__).resolve().parents[2] / "scripts"))
from profile_package_providers import prepare_profile_channel


def sha256(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def prepare_no_pip_channel(channel, records, target):
    """Omit the channel's injected pip requirement for the pip-free qualification."""
    for kind in ("packages", "packages.conda"):
        for record in records[target][kind].values():
            if record["name"] == "python":
                record["depends"] = [dep for dep in record["depends"] if dep.split()[0] != "pip"]
    (channel / target / "repodata.json").write_text(json.dumps(records[target]))


def main(helper, rcc_binary, cache, artifact=False):
    target = {("Linux", "x86_64"): "linux-64", ("Linux", "aarch64"): "linux-aarch64",
              ("Darwin", "arm64"): "osx-arm64", ("Darwin", "x86_64"): "osx-64",
              ("Windows", "AMD64"): "win-64"}[platform.system(), platform.machine()]
    source = subprocess.check_output(["git", "rev-parse", "HEAD"], text=True).strip()
    for conda, pypi in (("rattler", "pip"), ("rattler", "uv"), ("micromamba", "uv")):
        with tempfile.TemporaryDirectory(prefix="rcc-native-mixed-") as tmp:
            root = Path(tmp)
            home = root / "home"
            wheels = home / "wheels"
            wheels.mkdir(parents=True)
            channel, records = prepare_profile_channel(home, cache, target)
            if not any(records[target][key] for key in ("packages", "packages.conda")):
                raise RuntimeError(f"no verified archives for {target}")
            if pypi == "uv":
                prepare_no_pip_channel(channel, records, target)
                if conda == "micromamba":
                    # Micromamba otherwise injects pip even when the archive does not.
                    (home / "micromambarc").write_text("add_pip_as_python_dependency: false\n")
            dist = "provider_receipt-1.0.dist-info"
            wheel_path = wheels / "provider_receipt-1.0-py3-none-any.whl"
            with zipfile.ZipFile(wheel_path, "w") as wheel:
                files = {"provider_receipt.py": "value=306\n",
                         dist + "/METADATA": "Metadata-Version: 2.1\nName: provider-receipt\nVersion: 1.0\n",
                         dist + "/WHEEL": "Wheel-Version: 1.0\nGenerator: rcc-test\nRoot-Is-Purelib: true\nTag: py3-none-any\n"}
                files[dist + "/RECORD"] = "".join(name + ",,\n" for name in [*files, dist + "/RECORD"])
                for name, body in files.items():
                    wheel.writestr(name, body)
            manifest = root / "package.yaml"
            packages = "python=3.12.15, zlib=1.3.2" + (", pip=25.0.1" if pypi == "pip" else "")
            manifest.write_text(
                "dependencies: rcc-provider-plan-v1\nrcc:\n  schema-version: 1\n  layers:\n"
                f"    - provider: {conda}\n      channels: [local]\n      packages: [{packages}]\n"
                f"    - provider: {pypi}\n      packages: [provider-receipt==1.0]\n")
            env = dict(os.environ, ROBOCORP_HOME=str(home), PIP_NO_INDEX="1",
                       RCC_ENDPOINT_PYPI=wheels.as_uri()+"/", UV_NO_INDEX="1",
                       PIP_FIND_LINKS=str(wheels), UV_FIND_LINKS=str(wheels))
            proc = subprocess.run([str(rcc_binary), "holotree", "variables", str(manifest), "--json",
                                   "--no-retry-build", "--strict"], env=env, text=True, capture_output=True, timeout=600)
            if proc.returncode:
                raise RuntimeError(f"{conda}->{pypi} failed: {proc.stdout}\n{proc.stderr}")
            activation = {entry["key"]: entry["value"] for entry in json.loads(proc.stdout)}
            holotree = (home / "holotree").resolve(strict=True)
            prefix = Path(activation["CONDA_PREFIX"]).resolve(strict=True)
            python = Path(activation["PYTHON_EXE"]).resolve(strict=True)
            if not prefix.is_relative_to(holotree) or not python.is_relative_to(prefix):
                raise RuntimeError(f"interpreter containment failed: holotree={holotree}, prefix={prefix}, python={python}")
            probe = """
import json, platform, sys, zlib
from importlib.metadata import version, PackageNotFoundError
import provider_receipt
assert provider_receipt.value == 306
try:
    pip_version = version('pip')
except PackageNotFoundError:
    pip_version = None
print(json.dumps(dict(python=sys.executable, pythonVersion=platform.python_version(),
                      pipVersion=pip_version, zlibVersion=zlib.ZLIB_RUNTIME_VERSION)))
"""
            check = subprocess.run([str(python), "-I", "-c", probe],
                                   env={**env, **activation}, text=True, capture_output=True, check=True)
            runtime = json.loads(check.stdout)
            if not Path(runtime["python"]).resolve(strict=True).is_relative_to(prefix):
                raise RuntimeError(f"staged Python launched an interpreter outside {prefix}")
            assert (runtime["pythonVersion"], runtime["pipVersion"], runtime["zlibVersion"]) == ("3.12.15", "25.0.1" if pypi == "pip" else None, "1.3.2"), runtime
            if "provider-receipt" not in (prefix / "golden-ee.yaml").read_text():
                raise RuntimeError(f"{conda}->{pypi}: wheel absent from environment inventory")
            owner_dists = json.loads((prefix / "rcc-provider-pypi-layer-0.json").read_text())
            layer_dists = json.loads((prefix / "rcc-provider-pypi-layer-1.json").read_text())
            if ("pip" in owner_dists) != (pypi == "pip") or layer_dists != ["provider-receipt"]:
                raise RuntimeError(f"{conda}->{pypi}: unexpected installed distribution ownership")
            if artifact:
                subprocess.run([sys.executable, str(Path(__file__).resolve().parents[2] / "scripts/qualify_provider_artifact.py"),
                                "--rcc", str(rcc_binary), "--environment", str(manifest),
                                "--publisher-home", str(home), "--wheel-dir", str(wheels),
                                "--target", target], check=True)
            print(json.dumps({"sourceSHA": source, "platform": target, "conda": conda, "pypi": pypi,
                              "helperSHA256": sha256(helper) if helper else None, "rccSHA256": sha256(rcc_binary),
                              "wheelSHA256": sha256(wheel_path), **runtime,
                              "inventory": True}))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    artifact = "--artifact" in sys.argv[1:]
    if artifact:
        parser.add_argument("--artifact", metavar="ASSEMBLED_RCC", required=True, dest="rcc", type=Path)
    else:
        parser.add_argument("helper", type=Path)
        parser.add_argument("rcc", type=Path)
    parser.add_argument("cache", nargs="?", type=Path)
    args = parser.parse_args()
    helper = None if artifact else args.helper.resolve(strict=True)
    rcc = args.rcc.resolve(strict=True)
    if args.cache:
        main(helper, rcc, args.cache.resolve(strict=True), artifact)
    else:
        with tempfile.TemporaryDirectory(prefix="rcc-seed-") as tmp:
            home = Path(tmp)
            seed = home / "conda.yaml"
            seed.write_text("channels: [conda-forge]\ndependencies: [python=3.12.15, pip=25.0.1, zlib=1.3.2]\n")
            subprocess.run([str(rcc), "holotree", "variables", str(seed), "--json", "--no-retry-build"],
                           check=True, env=dict(os.environ, ROBOCORP_HOME=tmp), stdout=subprocess.DEVNULL)
            main(helper, rcc, home / "pkgs", artifact)
