#!/usr/bin/env python3
"""Reconstruct an archived benchmark seed from its frozen records and SHA-256 manifest."""
import argparse
import concurrent.futures
import json
from pathlib import Path
from urllib.parse import quote

from seed_historical_profile import copy_verified


def restore(seed):
    receipt = json.loads((seed / "receipt.json").read_text())
    records = {}
    for subdir in ("linux-64", "noarch"):
        data = json.loads((seed / "verified-channel" / subdir / "repodata.json").read_text())
        for section in ("packages", "packages.conda"):
            records.update({(subdir, filename): record for filename, record in data[section].items()})
    packages = receipt["packages"]
    if len(packages) != receipt["package_count"] or len(packages) != len(records):
        raise ValueError("frozen inventory count mismatch")
    expected = set(records)
    for package in packages:
        filename, subdir = package["filename"], package["subdir"]
        if Path(filename).name != filename or not filename.endswith((".conda", ".tar.bz2")):
            raise ValueError("invalid frozen archive filename")
        expected.remove((subdir, filename))
        record = records[subdir, filename]
        if any(record[k] != package[k] for k in ("size", "sha256")):
            raise ValueError(f"frozen repodata mismatch: {filename}")

    def fetch(package):
        subdir, filename = package["subdir"], package["filename"]
        dest = seed / "records" / subdir
        url = f"https://conda.anaconda.org/conda-forge/{subdir}/{quote(filename)}"
        copy_verified(url, dest / filename, package["sha256"], package["size"])
        meta = dest / (filename + ".metadata") / "info" / "repodata_record.json"
        meta.parent.mkdir(parents=True, exist_ok=True)
        meta.write_text(json.dumps(dict(records[subdir, filename], fn=filename, subdir=subdir)) + "\n")
        return filename

    with concurrent.futures.ThreadPoolExecutor(max_workers=4) as pool:
        for i, filename in enumerate(pool.map(fetch, packages), 1):
            print(f"{i}/{len(packages)} verified {filename}", flush=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("seed", type=Path)
    restore(parser.parse_args().seed)
