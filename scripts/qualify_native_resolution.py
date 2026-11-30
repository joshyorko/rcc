#!/usr/bin/env python3
"""Linux integration regression for Conda libraries consumed by wheel executables.

Requires gcc, readelf, Docker, verified cached Conda archives, and assembled RCC.
All package inputs are local; no loader variables or host files are modified.
"""
import argparse
import hashlib
import io
import json
import os
from pathlib import Path
import platform
import subprocess
import tarfile
import tempfile
import zipfile

from profile_package_providers import prepare_profile_channel, sha


SONAME = "librcc_native_313.so.1"
PROBE = "rcc-native-probe"


def run(argv, **kwargs):
    return subprocess.run([str(x) for x in argv], text=True, capture_output=True,
                          timeout=600, **kwargs)


def require(result):
    if result.returncode:
        raise RuntimeError(f"exit {result.returncode}: {result.stdout}\n{result.stderr}")
    return result


def fixtures(root, channel, records, target, fixed):
    lib = root / SONAME
    source = root / "library.c"
    source.write_text("int rcc_receipt(void) { return 313; }\n")
    require(run(["gcc", "-shared", "-fPIC", source, f"-Wl,-soname,{SONAME}", "-o", lib]))
    source = root / "probe.c"
    source.write_text('''#define _GNU_SOURCE
#include <dlfcn.h>
#include <stdio.h>
extern int rcc_receipt(void);
int main(void) {
    Dl_info info;
    if (rcc_receipt() != 313 || !dladdr((void *)rcc_receipt, &info)) return 1;
    puts(info.dli_fname);
    return 0;
}
''')
    executable = root / PROBE
    command = ["gcc", "-fPIC", source, "-L" + str(root), "-l:" + SONAME, "-ldl", "-o", executable]
    if fixed:
        command += ["-Wl,--enable-new-dtags,-rpath,$ORIGIN/../lib"]
    require(run(command))
    metadata = require(run(["readelf", "-d", executable])).stdout
    assert SONAME in metadata
    assert ("$ORIGIN/../lib" in metadata) == fixed
    record = dict(name="native-receipt", version="1", build="0", build_number=0,
                  depends=[], subdir=target)
    archive = channel / target / "native-receipt-1-0.tar.bz2"
    files = {"lib/" + SONAME: lib.read_bytes()}
    paths = dict(paths_version=1, paths=[dict(_path=name, path_type="hardlink",
                 size_in_bytes=len(body), sha256=hashlib.sha256(body).hexdigest())
                 for name, body in files.items()])
    files.update({"info/index.json": json.dumps(record).encode(),
                  "info/files": ("lib/" + SONAME + "\n").encode(),
                  "info/paths.json": json.dumps(paths).encode()})
    with tarfile.open(archive, "w:bz2") as tar:
        for name, body in files.items():
            item = tarfile.TarInfo(name)
            item.mode, item.size, item.mtime = 0o644, len(body), 0
            tar.addfile(item, io.BytesIO(body))
    record.update(size=archive.stat().st_size, sha256=sha(archive))
    records[target]["packages"][archive.name] = record
    (channel / target / "repodata.json").write_text(json.dumps(records[target]))
    wheels = channel.parent / "wheels"
    wheels.mkdir()
    dist = "provider_receipt-1.0.dist-info"
    tag = "py3-none-linux_" + platform.machine()
    wheel_path = wheels / f"provider_receipt-1.0-{tag}.whl"
    files = {"provider_receipt.py": b"value=306\n",
             "provider_receipt-1.0.data/scripts/" + PROBE: executable.read_bytes(),
             dist + "/METADATA": b"Metadata-Version: 2.1\nName: provider-receipt\nVersion: 1.0\n",
             dist + "/WHEEL": f"Wheel-Version: 1.0\nRoot-Is-Purelib: false\nTag: {tag}\n".encode()}
    files[dist + "/RECORD"] = "".join(name + ",,\n" for name in [*files, dist + "/RECORD"]).encode()
    with zipfile.ZipFile(wheel_path, "w") as wheel:
        for name, body in files.items():
            item = zipfile.ZipInfo(name, date_time=(2020, 1, 1, 0, 0, 0))
            item.external_attr = (0o100755 if name.endswith(PROBE) else 0o100644) << 16
            wheel.writestr(item, body)
    return wheels, lib, sha(wheel_path)


def container_probe(image, root, executable, host_lib=None):
    argv = ["docker", "run", "--rm", "--network=none", "--read-only", "--cap-drop=ALL",
            "--security-opt=no-new-privileges", "--user", f"{os.getuid()}:{os.getgid()}",
            "-v", f"{root}:{root}:ro"]
    if host_lib:
        argv += ["-v", f"{host_lib}:/usr/lib/{SONAME}:ro"]
    return run([*argv, "--entrypoint", executable, image])


def qualify(args, root, provider, fixed):
    home = root / "home"
    home.mkdir()
    channel, records = prepare_profile_channel(home, args.cache, args.target)
    wheels, lib, wheel_hash = fixtures(root, channel, records, args.target, fixed)
    env = {k: v for k, v in os.environ.items()
           if k not in ("LD_LIBRARY_PATH", "LD_PRELOAD", "DYLD_LIBRARY_PATH")}
    env.update(ROBOCORP_HOME=str(home), HOME=str(home), TMPDIR=str(root),
               PIP_NO_INDEX="1", UV_NO_INDEX="1", PIP_FIND_LINKS=str(wheels),
               UV_FIND_LINKS=str(wheels), RCC_ENDPOINT_PYPI=wheels.as_uri() + "/")
    manifest = root / "conda.yaml"
    base = ("dependencies: rcc-provider-plan-v1\nrcc:\n  schema-version: 1\n  layers:\n"
            f"    - provider: {provider}\n      channels: [local]\n"
            "      packages: [python=3.12.15, pip=25.0.1, zlib=1.3.2, native-receipt=1]\n"
            "    - provider: uv\n      packages: [provider-receipt==1.0]\n")
    manifest.write_text(base)
    argv = [args.rcc, "holotree", "variables", manifest, "--json", "--no-retry-build", "--strict"]
    activation = {item["key"]: item["value"] for item in
                  json.loads(require(run(argv, env=env, cwd=root)).stdout)}
    prefix = Path(activation["CONDA_PREFIX"])
    assert "LD_LIBRARY_PATH" not in activation and "LD_PRELOAD" not in activation
    executable = prefix / "bin" / PROBE
    assert (prefix / "lib" / SONAME).is_file() and executable.is_file()
    # The same broken binary fails without the disposable system library and
    # succeeds with it. Fixed binaries must prefer the prefix in both cases.
    absent = container_probe(args.image, root, executable)
    present = require(container_probe(args.image, root, executable, lib))
    if fixed:
        require(absent)
        assert Path(absent.stdout.strip()).resolve() == prefix / "lib" / SONAME
        assert Path(present.stdout.strip()).resolve() == prefix / "lib" / SONAME
    else:
        assert absent.returncode and SONAME in absent.stderr
        assert present.stdout.strip() in ("/usr/lib/" + SONAME, "/lib/" + SONAME), present.stdout
    # Post-install uses the same loader contract as a normal child process.
    manifest.write_text(base + f"rccPostInstall: [{PROBE}]\n")
    post = run(argv, env=env, cwd=root)
    if not fixed:
        assert post.returncode and SONAME in post.stderr, (post.returncode, post.stdout, post.stderr)
        print(json.dumps(dict(provider=provider, fixed=False, hostAbsentExit=absent.returncode,
                              hostPresentResolution=present.stdout.strip(), postInstallExit=post.returncode,
                              wheelSHA256=wheel_hash)))
        return
    activation = {item["key"]: item["value"] for item in json.loads(require(post).stdout)}
    prefix = Path(activation["CONDA_PREFIX"])
    probe = root / "task.py"
    probe.write_text("import os, pathlib, subprocess\n"
                     f"p = pathlib.Path(subprocess.check_output(['{PROBE}'], text=True).strip()).resolve()\n"
                     f"assert p == pathlib.Path(os.environ['CONDA_PREFIX']) / 'lib' / '{SONAME}', p\n"
                     "print('NATIVE_RESOLUTION_OK')\n")
    project = root / "project"
    project.mkdir()
    robot = project / "robot.yaml"
    robot.write_text("tasks:\n  Probe:\n    shell: python ../task.py\nenvironmentConfigs: [../conda.yaml]\nartifactsDir: output\n")
    for phase in ("first-task", "warm-task"):
        task = require(run([args.rcc, "run", "-r", robot, "-t", "Probe"], env=env, cwd=root))
        assert "NATIVE_RESOLUTION_OK" in task.stdout
    warm = require(run([*argv, "--no-build"], env=env, cwd=root))
    warm_activation = {item["key"]: item["value"] for item in json.loads(warm.stdout)}
    assert warm_activation["RCC_ENVIRONMENT_HASH"] == activation["RCC_ENVIRONMENT_HASH"]
    require(run([args.rcc, "holotree", "check"], env=env, cwd=root))
    if args.artifact:
        artifact_result = require(run(["python3", Path(__file__).with_name("qualify_provider_artifact.py"),
                     "--rcc", args.rcc, "--environment", manifest, "--publisher-home", home,
                     "--wheel-dir", wheels, "--native-probe", PROBE, "--target", args.target], env=env))
        artifact_receipt = json.loads(artifact_result.stdout.splitlines()[-1])
        assert artifact_receipt["execExitCode"] == 0
    assert "provider-receipt" in (prefix / "golden-ee.yaml").read_text()
    assert json.loads((prefix / "rcc-provider-pypi-layer-1.json").read_text()) == ["provider-receipt"]
    print(json.dumps(dict(provider=provider, fixed=True, hostAbsentResolution=absent.stdout.strip(),
                          hostPresentResolution=present.stdout.strip(), postInstall=True,
                          taskSubprocess=True, warmNoBuild=True, holotreeCheck=True,
                          artifact=args.artifact, artifactDigest=artifact_receipt["artifactDigest"] if args.artifact else None,
                          wheelSHA256=wheel_hash)))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--rcc", required=True, type=Path)
    parser.add_argument("--cache", required=True, type=Path)
    parser.add_argument("--image", required=True, help="Existing glibc Linux Docker image (prefer digest)")
    parser.add_argument("--scratch-parent", required=True, type=Path)
    parser.add_argument("--artifact", action="store_true")
    args = parser.parse_args()
    if platform.system() != "Linux":
        parser.error("Linux ELF qualification only; Windows/macOS are not qualified")
    args.target = {"x86_64": "linux-64", "aarch64": "linux-aarch64"}[platform.machine()]
    args.rcc, args.cache = args.rcc.resolve(strict=True), args.cache.resolve(strict=True)
    print(json.dumps(dict(rccSHA256=sha(args.rcc), platform=args.target,
                          version=require(run([args.rcc, "version"], env=dict(os.environ,
                          ROBOCORP_HOME=str(args.scratch_parent)))).stdout.strip())))
    for provider in ("micromamba", "rattler"):
        for fixed in (False, True):
            with tempfile.TemporaryDirectory(prefix="native-", dir=args.scratch_parent) as tmp:
                root = Path(tmp)
                root.chmod(0o755)
                qualify(args, root, provider, fixed)


if __name__ == "__main__":
    main()
