"""Replay fixed, faulted and restored configurations for every property."""
import argparse
from pathlib import Path
import shutil
import subprocess
import sys

here = Path(__file__).resolve().parent
parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument('output', type=Path)
out = parser.parse_args().output
out.mkdir(parents=True, exist_ok=False)
for fault, rule in {'lock': 'SingleWriter', 'publish': 'VerifiedPublication',
                    'admission': 'SafeAdmission', 'identity': 'SameIdentity'}.items():
    work = out / fault
    work.mkdir()
    for name in ('ProviderLifecycle.tla', 'ProviderLifecycle.cfg'):
        shutil.copyfile(here / name, work / name)
    (work / 'ProviderLifecycle-broken.cfg').write_text(
        f'SPECIFICATION Spec\nCONSTANT Fault = "{fault}"\nINVARIANT {rule}\n')
    subprocess.run([sys.executable, here.parents[1] / 'verify-execution-lifecycle/scripts/check_models.py',
                    work / 'ProviderLifecycle.tla', '--out', work / 'results'], check=True)
