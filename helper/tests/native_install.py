"""Install a checksum-pinned local package with the native helper."""
import hashlib
import io
import os
import json
import platform
import subprocess
import sys
import tarfile
import tempfile
from pathlib import Path


def check(binary, rcc_binary, root):
    target = {
        ("Linux", "x86_64"): "linux-64", ("Linux", "aarch64"): "linux-aarch64",
        ("Darwin", "arm64"): "osx-arm64", ("Darwin", "x86_64"): "osx-64",
        ("Windows", "AMD64"): "win-64",
    }[platform.system(), platform.machine()]
    channel = root / "channel" / target
    channel.mkdir(parents=True)
    record = dict(name="receipt", version="1", build="0", build_number=0,
                  depends=[], subdir=target)
    archive = channel / "receipt-1-0.tar.bz2"
    marker = "share/rcc-receipt"
    windows = os.name == "nt"
    hook = "etc/conda/activate.d/" + ("unset-sentinel.bat" if windows else "unset-sentinel.sh")
    hook_body = b"set RCC_UNSET_SENTINEL=\r\n" if windows else b"unset RCC_UNSET_SENTINEL\n"
    payload = b"installed\n"
    paths = {"paths_version": 1, "paths": [
        {"_path": path, "path_type": "hardlink", "size_in_bytes": len(data),
         "sha256": hashlib.sha256(data).hexdigest()}
        for path, data in [(marker, payload), (hook, hook_body)]
    ]}
    legacy = "share/legacy-entry"
    link = "share/receipt-link"
    paths["paths"].append({"_path": legacy, "path_type": "hardlink"})
    if not windows:
        paths["paths"].append({"_path": link, "path_type": "softlink"})
    with tarfile.open(archive, "w:bz2") as tar:
        for name, body in [(marker, payload), (hook, hook_body), (legacy, b"legacy"),
                           ("info/paths.json", json.dumps(paths).encode()),
                           ("info/files", "".join(p["_path"] + "\n" for p in paths["paths"]).encode()),
                           ("info/index.json", json.dumps(record).encode())]:
            item = tarfile.TarInfo(name)
            item.size = len(body)
            tar.addfile(item, io.BytesIO(body))
        if not windows:
            item = tarfile.TarInfo(link)
            item.type, item.linkname = tarfile.SYMTYPE, "rcc-receipt"
            tar.addfile(item)
    record.update(size=archive.stat().st_size, sha256=hashlib.sha256(archive.read_bytes()).hexdigest())
    (channel / "repodata.json").write_text(json.dumps({"info": {"subdir": target},
        "packages": {archive.name: record}, "repodata_version": 1}))
    request = dict(protocol=1, prefix=str(root/"prefix"), cache=str(root/"cache"),
                   platform=target, channels=[str(channel.parent)], packages=["receipt=1"])
    subprocess.run([binary], input=json.dumps(request), text=True, check=True)
    assert (root/"prefix"/marker).read_bytes() == b"installed\n"
    # Each helper invocation gets a fresh prefix and a new in-process cache revision.
    cases = ["valid", "digest", "missing", "legacy-missing"]
    if not windows:
        cases.append("link-type")
    # The pinned upstream cache lock starts with its persisted extraction revision.
    revision_file = root / "cache" / "receipt-1-0.lock"
    for case in cases:
        previous = revision_file.read_bytes()[:8]
        assert len(previous) == 8
        (cached,) = (root / "cache").rglob(marker)
        assert not cached.samefile(root / "prefix" / marker)
        if case == "digest":
            cached.write_bytes(b"x" * len(payload))
        elif case == "missing":
            cached.unlink()
        elif case == "legacy-missing":
            (cached.parent / "legacy-entry").unlink()
        elif case == "link-type":
            cached_link = cached.parent / "receipt-link"
            assert cached_link.is_symlink()
            cached_link.unlink()
            cached_link.write_text("unavailable link")
        prefix = root / ("reused-" + case)
        subprocess.run([binary], input=json.dumps(dict(request, prefix=str(prefix))),
                       text=True, check=True, timeout=150)
        current = revision_file.read_bytes()[:8]
        assert len(current) == 8 and (current == previous) == (case == "valid"), case
        assert (prefix / marker).read_bytes() == payload
        assert (root / "prefix" / marker).read_bytes() == payload
        assert (prefix / legacy).read_bytes() == b"legacy"
        if not windows:
            assert (prefix / link).is_symlink() and (prefix / link).read_bytes() == payload
    print(json.dumps({"full_cache_validation": cases}))
    installed = json.loads((root/"prefix/conda-meta/receipt-1-0.json").read_text())
    assert installed["sha256"] == record["sha256"]
    delta = json.loads(subprocess.check_output(
        [binary, "activate", root / "prefix"], env=dict(os.environ, RCC_UNSET_SENTINEL="inherited"),
        text=True, timeout=150))
    assert delta.get("RCC_UNSET_SENTINEL") == "", delta.keys()
    helper_hash = hashlib.sha256(binary.read_bytes()).hexdigest()
    rcc_hash = hashlib.sha256(rcc_binary.read_bytes()).hexdigest()
    print(json.dumps({"source": subprocess.check_output(["git", "rev-parse", "HEAD"], text=True).strip(), "rccSHA256": rcc_hash, "platform": target, "helperSHA256": helper_hash,
                      "installedSHA256": installed["sha256"]}))
    # RCC resolves "local" from ROBOCORP_HOME/channel.
    (channel.parent / "channeldata.json").write_text("{}")
    manifest = root / "conda.yaml"
    manifest.write_text("dependencies: rcc-provider-plan-v1\nrcc:\n  schema-version: 1\n  layers:\n    - provider: rattler\n      channels: [local]\n      packages: [receipt=1]\n")
    env = dict(os.environ, ROBOCORP_HOME=str(root), RCC_UNSET_SENTINEL="inherited")
    subprocess.run([rcc_binary, "holotree", "variables", manifest, "--json"],
                   cwd=root, env=env, check=True, stdout=subprocess.DEVNULL)
    if not windows:
        assert (root / "rattler-cache").stat().st_mode & 0o077 == 0
    spaces = [p for p in (root/"holotree").glob("*/share/rcc-receipt")
              if (p.parents[1]/"golden-ee.yaml").is_file()]
    assert spaces and all(p.read_bytes() == b"installed\n" for p in spaces)
    for receipt in spaces:
        activation = json.loads((receipt.parents[1] / "rcc_activate.json").read_text())
        assert activation.get("RCC_UNSET_SENTINEL") == "", activation.keys()
    assert any("name: receipt" in (p.parents[1]/"golden-ee.yaml").read_text() for p in spaces)
    print(json.dumps({"materialized": True, "inventory": "receipt", "platform": target}))
    # A provider layer may be cached before post-install. Only a complete
    # build may satisfy the final blueprint when all building is disabled.
    command = [rcc_binary, "holotree", "variables", manifest, "--json", "--no-retry-build"]
    subprocess.run([*command, "--no-build"], cwd=root, env=env, check=True,
                   capture_output=True, timeout=150)
    unavailable = "rcc-qualification-absent-post-install"
    with manifest.open("a") as stream:
        stream.write(f"rccPostInstall: [{unavailable}]\n")
    failed = subprocess.run(command, cwd=root, env=env, capture_output=True,
                            text=True, timeout=150)
    assert failed.returncode and unavailable in failed.stderr, failed.stderr
    lookup = subprocess.run([*command, "--no-build"], cwd=root, env=env,
                            capture_output=True, text=True, timeout=150)
    assert lookup.returncode and "could not be found from hololib cache" in lookup.stderr, lookup.stderr
    print(json.dumps({"failed_final_blueprint_absent": True, "platform": target}))


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as tmp:
        check(Path(sys.argv[1]).resolve(strict=True), Path(sys.argv[2]).resolve(strict=True), Path(tmp))
