#!/usr/bin/env python3
"""Verify RCC onboarding docs, links, TOC cleanliness, and README Linux first-run."""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import re
import subprocess
import sys
import tempfile
import urllib.request
import xml.etree.ElementTree as ET
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
if str(ROOT) not in sys.path:
    sys.path.insert(0, str(ROOT))

from scripts import toc as toc_module

ONBOARDING_DOCS = (
    "README.md",
    "docs/README.md",
    "docs/toc.md",
    "docs/quickstart.md",
    "docs/release-process.md",
    "docs/package-providers.md",
    "docs/capability-inventory.md",
    "docs/providers.md",
    "docs/holotree.md",
    "docs/roadmap.md",
    "docs/cloud-commands.md",
    "docs/features.md",
    "docs/profile_configuration.md",
    "docs/environment-caching.md",
)

LINK_RE = re.compile(r"!?\[[^\]]*\]\((<[^>]+>|[^)\s]+)\)")
HEADING_RE = re.compile(r"^\s*#{1,6}\s+(.*?)\s*$")
ANCHOR_NAME_RE = re.compile(r'<a\s+name="([^"]+)"')
FENCE_RE = re.compile(r"^\s*```")


def extract_anchors(path: Path) -> set[str]:
    anchors: set[str] = set()
    counts: dict[str, int] = {}
    in_code = False
    for line in path.read_text(encoding="utf-8").splitlines():
        if FENCE_RE.match(line):
            in_code = not in_code
            continue
        if in_code:
            continue
        match = HEADING_RE.match(line)
        if match:
            base = toc_module.unify(match.group(1))
            seen = counts.get(base, 0)
            counts[base] = seen + 1
            anchors.add(base if seen == 0 else f"{base}-{seen}")
        for anchor in ANCHOR_NAME_RE.finditer(line):
            anchors.add(anchor.group(1))
    return anchors


def check_links() -> None:
    anchor_cache: dict[Path, set[str]] = {}
    errors: list[str] = []
    checked = 0
    for rel in ONBOARDING_DOCS:
        path = ROOT / rel
        in_code = False
        for lineno, line in enumerate(path.read_text(encoding="utf-8").splitlines(), 1):
            if FENCE_RE.match(line):
                in_code = not in_code
                continue
            if in_code:
                continue
            for match in LINK_RE.finditer(line):
                raw = match.group(1).strip()
                if raw.startswith("<") and raw.endswith(">"):
                    raw = raw[1:-1]
                if raw.startswith(("http://", "https://", "mailto:")):
                    continue
                checked += 1
                target_part, _, frag = raw.partition("#")
                if not target_part:
                    target = path
                elif target_part.startswith("/"):
                    target = (ROOT / target_part.lstrip("/")).resolve()
                else:
                    target = (path.parent / target_part).resolve()
                if not target.exists():
                    errors.append(f"{rel}:{lineno}: missing link target {raw!r}")
                    continue
                if frag and target.suffix == ".md":
                    anchors = anchor_cache.setdefault(target, extract_anchors(target))
                    if frag not in anchors:
                        errors.append(
                            f"{rel}:{lineno}: missing anchor #{frag} in {target.relative_to(ROOT)}"
                        )
    if errors:
        raise RuntimeError("Markdown link/anchor failures:\n" + "\n".join(errors))
    print(f"Verified {checked} local links/anchors across {len(ONBOARDING_DOCS)} docs.")


def check_svg() -> None:
    svg_path = ROOT / "docs" / "rcc-artifact-flow.svg"
    tree = ET.parse(svg_path)
    root = tree.getroot()
    if not root.tag.endswith("svg"):
        raise RuntimeError(f"{svg_path} root tag is not svg: {root.tag}")
    print(f"Verified well-formed SVG: {svg_path.relative_to(ROOT)}")


def check_toc_clean() -> None:
    toc_path = ROOT / "docs" / "toc.md"
    before = toc_path.read_bytes()
    previous = Path.cwd()
    try:
        os.chdir(ROOT)
        toc_module.process()
    finally:
        os.chdir(previous)
    after = toc_path.read_bytes()
    if before != after:
        toc_path.write_bytes(before)
        raise RuntimeError("docs/toc.md is out of date; run `python3 scripts/toc.py`")
    print("Verified docs/toc.md matches scripts/toc.py output.")


def extract_section_shell_block(markdown: str, heading_prefix: str) -> str:
    lines = markdown.splitlines()
    start = None
    for idx, line in enumerate(lines):
        if line.startswith(heading_prefix):
            start = idx + 1
            break
    if start is None:
        raise RuntimeError(f"Heading starting with {heading_prefix!r} not found in README.md")
    in_block = False
    collected: list[str] = []
    for line in lines[start:]:
        if not in_block:
            if line.strip() == "```sh":
                in_block = True
            elif line.startswith("## "):
                break
        else:
            if line.strip() == "```":
                return "\n".join(collected) + "\n"
            collected.append(line)
    raise RuntimeError(f"No ```sh block found under heading {heading_prefix!r}")


def install_verified(payload: bytes, digest: str, destination: Path) -> None:
    if not re.fullmatch(r"sha256:[0-9a-f]{64}", digest):
        raise RuntimeError("Release asset has no valid SHA-256 digest")
    if "sha256:" + hashlib.sha256(payload).hexdigest() != digest:
        raise RuntimeError("Release download SHA-256 mismatch; installation left untouched")
    staged = destination.with_suffix(".tmp")
    try:
        staged.write_bytes(payload)
        staged.chmod(0o755)
        staged.replace(destination)
    finally:
        staged.unlink(missing_ok=True)


def readme_project(markdown: str) -> dict[str, str]:
    section = markdown.split("## Run your first project\n", 1)[1].split("\n## ", 1)[0]
    files = dict(re.findall(r"`([^`]+)`:\n\n```(?:yaml|python)\n(.*?)```", section, re.S))
    if set(files) != {"conda.yaml", "robot.yaml", "task.py"}:
        raise RuntimeError("README project must declare its three runnable files")
    return files


def run_readme_linux_smoke() -> None:
    if sys.platform != "linux" or os.uname().machine not in ("x86_64", "amd64"):
        raise RuntimeError("README runtime smoke requires Linux amd64")

    readme = (ROOT / "README.md").read_text(encoding="utf-8")
    files = readme_project(readme)
    run_block = extract_section_shell_block(readme, "## Run your first project")
    api = "https://api.github.com/repos/joshyorko/rcc/releases/latest"
    with urllib.request.urlopen(api, timeout=60) as response:
        release = json.load(response)
    asset = next(item for item in release["assets"] if item["name"] == "rcc-linux64")
    expected_version = release["tag_name"]

    with tempfile.TemporaryDirectory(prefix="rcc-docs-smoke-") as tmp_str:
        tmp = Path(tmp_str)
        fake_home = tmp / "home"
        work_dir = tmp / "work"
        fake_home.mkdir()
        work_dir.mkdir()
        existing = tmp / "rcc"
        sentinel = b"existing installation"
        existing.write_bytes(sentinel)
        try:
            install_verified(b"corrupt download", asset.get("digest", ""), existing)
        except RuntimeError:
            pass
        else:
            raise RuntimeError("Corrupted download unexpectedly succeeded")
        if existing.read_bytes() != sentinel:
            raise RuntimeError("Corrupted download overwrote existing RCC")

        with urllib.request.urlopen(asset["browser_download_url"], timeout=120) as response:
            install_verified(response.read(), asset.get("digest", ""), existing)

        env = os.environ.copy()
        env["HOME"] = str(fake_home)
        env["ROBOCORP_HOME"] = str(tmp / "rcc-home")
        env["RCC_HOLOTREE_MODE"] = "private"
        env["PATH"] = f"{tmp}:{env.get('PATH', '')}"
        version = subprocess.run([str(existing), "--version"], env=env,
                                 capture_output=True, text=True, check=True)
        if version.stdout.strip() != expected_version:
            raise RuntimeError(f"Downloaded RCC does not report {expected_version}")
        print(f"Verified release download digest and version: {expected_version}, Linux amd64")

        for name, content in files.items():
            (work_dir / name).write_text(content, encoding="utf-8")
        for phase in ("cold", "warm"):
            result = subprocess.run(
                ["sh", "-ec", run_block], cwd=work_dir, env=env,
                capture_output=True, text=True, timeout=600,
            )
            combined = result.stdout + "\n" + result.stderr
            if result.returncode or "Hello from RCC! Python 3.12.11" not in combined:
                raise RuntimeError(f"README {phase} execution failed:\n{combined[-3000:]}")
            if phase == "warm" and "Running micromamba phase" in combined:
                raise RuntimeError("Warm README execution rebuilt the environment")
            print(f"Verified README {phase} execution succeeded")


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--skip-runtime-smoke",
        action="store_true",
        help="Run offline structural, TOC, SVG, and link/anchor checks only.",
    )
    args = parser.parse_args()

    check_toc_clean()
    check_svg()
    check_links()
    if not args.skip_runtime_smoke:
        run_readme_linux_smoke()
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
