"""Exercise each independent fault with the repository's pinned TLC driver."""
import argparse
from pathlib import Path
import shutil
import subprocess
import sys

here = Path(__file__).resolve().parent
parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("output", type=Path)
args = parser.parse_args()
args.output.mkdir(parents=True, exist_ok=False)
source = here / "OrderedPlan.tla"
config = source.with_suffix(".cfg")
for fault, rule in {"downgrade": "DowngradeRejected", "legacy": "LegacyUnchanged",
                    "key": "CompatiblePrefix", "ownership": "Ownership",
                    "record": "CompleteBeforeReady"}.items():
    work = args.output / fault
    work.mkdir()
    shutil.copyfile(source, work / source.name)
    shutil.copyfile(config, work / config.name)
    (work / "OrderedPlan-broken.cfg").write_text(
        f'SPECIFICATION Spec\nCONSTANT Fault = "{fault}"\nINVARIANT {rule}\n')
    subprocess.run([sys.executable, here.parents[1] / "verify-execution-lifecycle/scripts/check_models.py",
                    work / source.name, "--out", work / "results"], check=True)
