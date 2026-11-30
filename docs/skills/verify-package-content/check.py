"""Run bounded policy controls and the private Go overlay in a prepared checkout."""
import hashlib
import os
from pathlib import Path
import subprocess
import sys
import tempfile

root = Path(__file__).resolve().parent
repo, output = (Path(p).resolve() for p in sys.argv[1:])
output.mkdir(parents=True, exist_ok=False)
jar = Path(os.environ['TLA2TOOLS']).resolve()
if hashlib.sha256(jar.read_bytes()).hexdigest() != '936a262061c914694dfd669a543be24573c45d5aa0ff20a8b96b23d01e050e88':
    raise SystemExit('Expected the official TLC jar from TLA+ tools release v1.7.4')


def check(spec, config, label, violation=None, only_rule=None):
    with tempfile.TemporaryDirectory(dir=output) as stage:
        work = Path(stage)
        model = spec + '.tla'
        (work / model).write_bytes((root / model).read_bytes())
        cfg = (root / (config + '.cfg')).read_text()
        if only_rule:
            cfg = cfg.split('INVARIANT')[0] + 'INVARIANT ' + only_rule + '\n'
        (work / 'run.cfg').write_text(cfg)
        run = subprocess.run(
            [os.environ.get('JAVA', 'java'), '-cp', str(jar), 'tlc2.TLC',
             '-workers', '1', '-config', 'run.cfg', model],
            cwd=work, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
        log = output / (label + '.log')
        log.write_bytes(run.stdout)
        expected = 12 if violation else 0
        if run.returncode != expected or (violation and
                f'Invariant {violation} is violated'.encode() not in run.stdout):
            raise SystemExit(f'{label}: inspect {log}')


check('PackageContent', 'checked', 'checked')
check('PackageContent', 'unchecked', 'unchecked', 'PackageIntegrity')
check('PackageContent', 'checked', 'restored')
check('WorkerRestore', 'fixed', 'private')
check('WorkerRestore', 'shared', 'shared-fallback', 'Fallback')
check('WorkerRestore', 'shared', 'shared-isolation', 'Isolation', only_rule='Isolation')
check('WorkerRestore', 'misdirected', 'wrong-target', 'IntendedTarget')
check('WorkerRestore', 'fixed', 'private-restored')
subprocess.run([sys.executable, root / 'replay.py', repo, output / 'go'], check=True)
