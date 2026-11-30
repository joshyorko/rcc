#!/usr/bin/env python3
"""Build a private Playwright wheel with its package-sourced libatomic runtime.

Proposed upstream packaging fix, not an RCC runtime hook. Requires wheel and
patchelf. Inputs are explicit, digest-verified build artifacts, never host DSOs.
Linux x86_64 / Playwright 1.65.2 is the qualified target.
"""
import argparse
import hashlib
import json
import os
from pathlib import Path
import shutil
import struct
import subprocess
import tempfile

from wheel.wheelfile import WheelFile

RUNTIME_SHA256 = "e031634c3a928f9594eba868bc46ef5230d6571a364a0c63215b06c4563bfcea"
LIBRARY_SHA256 = "12225c5780d6a97b3b7fd559f29a1d6afc5480a9981ce5e3bbf4219587286aa3"
NODE_SHA256 = "d931c649850ffa7155b8ceffb400dc916ef325866e509cc52ae36e33e8fbb9a9"


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def checked(argv):
    return subprocess.check_output([str(x) for x in argv], text=True).strip()


def check_elf(path):
    header = path.read_bytes()[:20]
    if header[:6] != b"\x7fELF\x02\x01" or struct.unpack_from("<H", header, 18)[0] != 62:
        raise ValueError(f"expected Linux x86_64 ELF input: {path.name}")


def repair(args):
    # WheelFile also timestamps its generated RECORD entry at close time.
    os.environ.setdefault("SOURCE_DATE_EPOCH", "1704067200")
    if digest(args.wheel) != args.wheel_sha256:
        raise ValueError("wheel digest mismatch")
    package = args.runtime_package.resolve(strict=True)
    record = json.loads((package / "info/repodata_record.json").read_text())
    if Path(record["fn"]).name != record["fn"]:
        raise ValueError("invalid package archive name")
    archive = package.parent / record["fn"]
    if record["name"] != "libgcc" or record["sha256"] != RUNTIME_SHA256 or digest(archive) != RUNTIME_SHA256:
        raise ValueError("expected verified Conda libgcc archive")
    library = (package / "lib/libatomic.so.1").resolve(strict=True)
    relative = library.relative_to(package).as_posix()
    paths = json.loads((package / "info/paths.json").read_text())["paths"]
    entry = next(p for p in paths if p["_path"] == relative)
    if digest(library) != entry["sha256"] or digest(library) != LIBRARY_SHA256:
        raise ValueError("libatomic differs from package inventory")
    check_elf(library)
    if checked([args.patchelf, "--print-soname", library]) != "libatomic.so.1":
        raise ValueError("unexpected libatomic SONAME")
    licenses = [args.licenses / name for name in ("COPYING3", "COPYING.RUNTIME")]
    for path in licenses:
        if not path.is_file() or not path.stat().st_size:
            raise ValueError(f"missing redistribution license: {path.name}")
    args.output.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="playwright-repair-", dir=args.scratch_parent) as tmp:
        root = Path(tmp)
        # WheelFile verifies RECORD hashes while extracting the trusted input.
        with WheelFile(args.wheel) as wheel:
            for member in wheel.infolist():
                path = Path(wheel.extract(member, root))
                mode = (member.external_attr >> 16) & 0o777
                if mode:
                    path.chmod(mode)
        node = root / "playwright/driver/node"
        check_elf(node)
        if digest(node) != NODE_SHA256:
            raise ValueError("unqualified Node binary; recheck ABI requirements before extending")
        needed = checked([args.patchelf, "--print-needed", node]).splitlines()
        if "libatomic.so.1" not in needed:
            raise ValueError("input does not reproduce the libatomic dependency")
        if checked([args.patchelf, "--print-rpath", node]):
            raise ValueError("unexpected existing Node search path; review before repair")
        runtime = node.parent / "lib"
        runtime.mkdir(exist_ok=False)
        shutil.copyfile(library, runtime / "libatomic.so.1")
        for path in licenses:
            shutil.copyfile(path, runtime / path.name)
        provenance = dict(package=record["fn"], packageSHA256=record["sha256"],
                          librarySHA256=digest(library), license=record["license"],
                          sourceWheelSHA256=args.wheel_sha256)
        (runtime / "provenance.json").write_text(json.dumps(provenance, indent=2) + "\n")
        node.chmod(0o755)
        checked([args.patchelf, "--set-rpath", "$ORIGIN/lib", node])
        info, = root.glob("*.dist-info")
        metadata = info / "WHEEL"
        lines = [line for line in metadata.read_text().splitlines()
                 if not line.startswith(("Tag:", "Root-Is-Purelib:"))]
        tag = "py3-none-manylinux_2_28_x86_64"
        metadata.write_text("\n".join([*lines, "Root-Is-Purelib: false", "Tag: " + tag]) + "\n")
        name = args.wheel.name.split("-py3-")[0] + "-" + tag + ".whl"
        output = args.output / name
        if output.exists():
            raise ValueError("output exists; refusing to replace a built wheel")
        (info / "RECORD").unlink()
        for path in root.rglob("*"):
            if path.is_file():
                os.utime(path, (1704067200, 1704067200))
        with WheelFile(output, "w") as wheel:
            wheel.write_files(root)
    # Re-read every entry with RECORD verification before accepting output.
    with WheelFile(output) as wheel:
        for name in wheel.namelist():
            wheel.read(name)
    print(json.dumps(dict(wheel=output.name, sha256=digest(output), **provenance)))
    return output


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--wheel", type=Path, required=True)
    parser.add_argument("--wheel-sha256", required=True)
    parser.add_argument("--runtime-package", type=Path, required=True)
    parser.add_argument("--licenses", type=Path, required=True)
    parser.add_argument("--patchelf", required=True)
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--scratch-parent", type=Path, required=True)
    repair(parser.parse_args())


if __name__ == "__main__":
    main()
