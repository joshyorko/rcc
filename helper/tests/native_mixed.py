"""Qualify mixed native and Python package providers with the native RCC build."""
import argparse
import hashlib
import io
import json
import os
import platform
import subprocess
import sys
import tarfile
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


def prepare_activation_contract(channel, records, target):
    """A native-only namesake must compose with a distinct Python distribution."""
    record = dict(name="provider-receipt", version="1.0", build="0", build_number=0,
                  depends=[], subdir=target)
    windows = os.name == "nt"
    hook = "etc/conda/activate.d/provider-contract." + ("bat" if windows else "sh")
    hook_body = ('set "RCC_PROVIDER_FILE=%CONDA_PREFIX%\\share\\rcc-provider\\required.txt"\r\n'
                 if windows else 'export RCC_PROVIDER_FILE="$CONDA_PREFIX/share/rcc-provider/required.txt"\n')
    files = {"share/rcc-provider/required.txt": b"provider-runtime-resource\n", hook: hook_body.encode()}
    paths = dict(paths_version=1, paths=[dict(_path=name, path_type="hardlink",
                 size_in_bytes=len(body), sha256=hashlib.sha256(body).hexdigest())
                 for name, body in files.items()])
    archive = channel / target / "provider-receipt-1.0-0.tar.bz2"
    with tarfile.open(archive, "w:bz2") as tar:
        for name, body in {**files, "info/index.json": json.dumps(record).encode(),
                           "info/files": "".join(name + "\n" for name in files).encode(),
                           "info/paths.json": json.dumps(paths).encode()}.items():
            item = tarfile.TarInfo(name)
            item.size = len(body)
            tar.addfile(item, io.BytesIO(body))
    record.update(size=archive.stat().st_size, sha256=sha256(archive))
    records[target]["packages"][archive.name] = record
    (channel / target / "repodata.json").write_text(json.dumps(records[target]))


def post_install_command(phase):
    windows = os.name == "nt"
    hook = "etc/conda/activate.d/postinstall-contract." + ("bat" if windows else "sh")
    body = ('set "RCC_POSTINSTALL_FILE=%CONDA_PREFIX%\\share\\rcc-provider\\required.txt"\r\n'
            if windows else 'export RCC_POSTINSTALL_FILE="$CONDA_PREFIX/share/rcc-provider/required.txt"\n')
    code = ("import provider_receipt,sys; from pathlib import Path; "
            f"Path(sys.prefix, {hook!r}).write_text({body!r}); "
            f"Path(sys.prefix, 'share/postinstall-phase').write_text({phase!r})")
    return 'python -B -c "' + code.replace('\\', '\\\\').replace('"', '\\"') + '"'


def main(helper, rcc_binary, cache, artifact=False):
    target = {("Linux", "x86_64"): "linux-64", ("Linux", "aarch64"): "linux-aarch64",
              ("Darwin", "arm64"): "osx-arm64", ("Darwin", "x86_64"): "osx-64",
              ("Windows", "AMD64"): "win-64"}[platform.system(), platform.machine()]
    source = subprocess.check_output(["git", "rev-parse", "HEAD"], text=True).strip()
    # The original four cases retain signed Artifact qualification. Additional
    # ordinary pip-present UV compositions exercise runtime integration only.
    cases = (("rattler", "pip", True), ("rattler", "uv", False),
             ("micromamba", "pip", True), ("micromamba", "uv", False),
             ("rattler", "uv", True), ("micromamba", "uv", True))
    for conda, pypi, owner_pip in cases:
        with tempfile.TemporaryDirectory(prefix="rcc-native-mixed-") as tmp:
            root = Path(tmp)
            home = root / "home"
            wheels = home / "wheels"
            wheels.mkdir(parents=True)
            channel, records = prepare_profile_channel(home, cache, target)
            if not any(records[target][key] for key in ("packages", "packages.conda")):
                raise RuntimeError(f"no verified archives for {target}")
            if not owner_pip:
                prepare_no_pip_channel(channel, records, target)
                if conda == "micromamba":
                    # Micromamba otherwise injects pip even when the archive does not.
                    (home / "micromambarc").write_text("add_pip_as_python_dependency: false\n")
            prepare_activation_contract(channel, records, target)
            dist = "provider_receipt-1.0.dist-info"
            wheel_path = wheels / "provider_receipt-1.0-py3-none-any.whl"
            with zipfile.ZipFile(wheel_path, "w") as wheel:
                files = {"provider_receipt.py": ("import os\nfrom pathlib import Path\n"
                         "assert Path(os.environ['RCC_PROVIDER_FILE']).read_text() == 'provider-runtime-resource\\n'\n"
                         "value=306\n"),
                         dist + "/METADATA": "Metadata-Version: 2.1\nName: provider-receipt\nVersion: 1.0\n",
                         dist + "/WHEEL": "Wheel-Version: 1.0\nGenerator: rcc-test\nRoot-Is-Purelib: true\nTag: py3-none-any\n"}
                files[dist + "/RECORD"] = "".join(name + ",,\n" for name in [*files, dist + "/RECORD"])
                for name, body in files.items():
                    wheel.writestr(name, body)
            manifest = root / "package.yaml"
            packages = "python=3.12.15, zlib=1.3.2, provider-receipt=1.0" + (", pip=25.0.1" if owner_pip else "")
            manifest.write_text(
                "dependencies: rcc-provider-plan-v1\nrcc:\n  schema-version: 1\n  layers:\n"
                f"    - provider: {conda}\n      channels: [local]\n      packages: [{packages}]\n"
                f"    - provider: {pypi}\n      packages: [provider-receipt==1.0, provider-receipt==1.0]\n"
                + "post-install: [" + json.dumps(post_install_command("cold")) + "]\n")
            env = dict(os.environ, ROBOCORP_HOME=str(home), PIP_NO_INDEX="1",
                       RCC_ENDPOINT_PYPI=wheels.as_uri()+"/", UV_NO_INDEX="1",
                       PIP_FIND_LINKS=str(wheels), UV_FIND_LINKS=str(wheels))
            for variable in ("RCC_PROVIDER_FILE", "RCC_POSTINSTALL_FILE"):
                env.pop(variable, None)
            proc = subprocess.run([str(rcc_binary), "holotree", "variables", str(manifest), "--json",
                                   "--no-retry-build", "--strict"], env=env, text=True, capture_output=True, timeout=600)
            if proc.returncode:
                raise RuntimeError(f"{conda}->{pypi} failed: {proc.stdout}\n{proc.stderr}")
            # Changing only post-install restores both provider layers. The
            # required activation resource must exist here as well as on cold build.
            manifest.write_text(manifest.read_text().replace(
                json.dumps(post_install_command("cold")), json.dumps(post_install_command("partial"))))
            partial = subprocess.run([str(rcc_binary), "holotree", "variables", str(manifest), "--json",
                                      "--no-retry-build", "--strict"], env=env, text=True, capture_output=True, timeout=600)
            if partial.returncode:
                raise RuntimeError(f"{conda}->{pypi} partial restore failed: {partial.stdout}\n{partial.stderr}")
            proc = subprocess.run([str(rcc_binary), "holotree", "variables", str(manifest), "--json", "--no-build"],
                                  env=env, text=True, capture_output=True, check=True, timeout=150)
            activation = {entry["key"]: entry["value"] for entry in json.loads(proc.stdout)}
            holotree = (home / "holotree").resolve(strict=True)
            prefix = Path(activation["CONDA_PREFIX"]).resolve(strict=True)
            python = Path(activation["PYTHON_EXE"]).resolve(strict=True)
            if "Installing layer" in (prefix / "rcc_plan.log").read_text():
                raise RuntimeError("post-install-only restore unexpectedly rebuilt provider layers")
            if (prefix / "share/postinstall-phase").read_text() != "partial":
                raise RuntimeError("post-install-only restore did not execute the updated command")
            if Path(activation["RCC_POSTINSTALL_FILE"]).resolve(strict=True) != prefix / "share/rcc-provider/required.txt":
                raise RuntimeError("post-install-generated activation was not captured")
            if not prefix.is_relative_to(holotree) or not python.is_relative_to(prefix):
                raise RuntimeError(f"interpreter containment failed: holotree={holotree}, prefix={prefix}, python={python}")
            probe = """
import json, platform, subprocess, sys, zlib
from importlib.metadata import version, PackageNotFoundError
import provider_receipt
assert provider_receipt.value == 306
subprocess.run([sys.executable, "-I", "-c", "import provider_receipt"], check=True)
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
            assert (runtime["pythonVersion"], runtime["pipVersion"], runtime["zlibVersion"]) == ("3.12.15", "25.0.1" if owner_pip else None, "1.3.2"), runtime
            golden_text = (prefix / "golden-ee.yaml").read_text()
            if "name: provider-receipt" not in golden_text or golden_text.count("name: provider-receipt") < 2 or "origin: pypi" not in golden_text:
                raise RuntimeError(f"{conda}->{pypi}: same-version Conda and PyPI namesake entries missing from environment inventory")
            owner_dists = json.loads((prefix / "rcc-provider-pypi-layer-0.json").read_text())
            layer_dists = json.loads((prefix / "rcc-provider-pypi-layer-1.json").read_text())
            if ("pip" in owner_dists) != owner_pip or layer_dists != ["provider-receipt"]:
                raise RuntimeError(f"{conda}->{pypi}: unexpected installed distribution ownership")
            # Conflicting same-layer requests belong to the installer, not
            # ownership preflight. Failed construction must not publish a final
            # blueprint or damage the prior warm environment.
            original_manifest = manifest.read_text()
            manifest.write_text(original_manifest.replace(
                "provider-receipt==1.0, provider-receipt==1.0",
                "provider-receipt==1.0, provider-receipt==2.0"))
            conflict_args = [str(rcc_binary), "holotree", "variables", str(manifest), "--json", "--no-retry-build"]
            conflict = subprocess.run(conflict_args, env=env, text=True, capture_output=True, timeout=150)
            if not conflict.returncode or "collides" in conflict.stderr or "provider-receipt" not in conflict.stderr:
                raise RuntimeError(f"conflicting requests were not rejected by the installer: {conflict.stderr}")
            lookup = subprocess.run([*conflict_args, "--no-build"], env=env, text=True, capture_output=True, timeout=150)
            if not lookup.returncode:
                raise RuntimeError("failed provider request published a final blueprint")
            manifest.write_text(original_manifest)
            subprocess.run([str(rcc_binary), "holotree", "variables", str(manifest), "--json", "--no-build"],
                           env=env, text=True, capture_output=True, check=True, timeout=150)
            qualify_artifact = artifact and not (pypi == "uv" and owner_pip)
            if qualify_artifact:
                robot = root / "robot.yaml"
                (root / "conda.yaml").write_text(manifest.read_text().replace("post-install:", "rccPostInstall:"))
                robot.write_text("environmentConfigs: [conda.yaml]\nartifactsDir: output\ntasks:\n  probe:\n    shell: python -c \"import provider_receipt\"\n")
                for source_manifest in (manifest, robot):
                    subprocess.run([sys.executable, str(Path(__file__).resolve().parents[2] / "scripts/qualify_provider_artifact.py"),
                                    "--rcc", str(rcc_binary), "--environment", str(source_manifest),
                                    "--publisher-home", str(home), "--wheel-dir", str(wheels),
                                    "--target", target], check=True, timeout=600)
            print(json.dumps({"sourceSHA": source, "platform": target, "conda": conda, "pypi": pypi,
                              "ownerPip": owner_pip, "artifactQualified": qualify_artifact,
                              "helperSHA256": sha256(helper) if helper else None, "rccSHA256": sha256(rcc_binary),
                              "wheelSHA256": sha256(wheel_path), **runtime,
                              "inventory": True, "coldActivation": True, "partialActivation": True,
                              "postInstallActivation": True, "warmReuse": True, "subprocessActivation": True,
                              "repeatedRequest": True, "conflictingRequestRejected": True, "failedFinalBlueprintAbsent": True}))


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
