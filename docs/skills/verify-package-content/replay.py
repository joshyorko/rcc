"""Exercise the regular-file DropFile boundary using private Go overlays."""
import argparse
import json
import os
from pathlib import Path
import subprocess
import tempfile

parser = argparse.ArgumentParser()
parser.add_argument('repo', type=Path)
parser.add_argument('output', type=Path)
args = parser.parse_args()
repo = args.repo.resolve()
out = args.output.resolve()
out.mkdir(parents=True, exist_ok=False)
fixture = Path(__file__).with_name('verified_copy_test.go.txt').resolve()
source = repo / 'htfs/functions.go'
original = source.read_text()
controls = {
    'reject-valid': ('if digest != hexdigest {', 'if len(hexdigest) != 0 || digest != hexdigest {'),
    'skip-rewrite': ('sink.Write(rewrite)', 'sink.Write(rewrite[:0])'),
}
healthy = 'PASS: TestPrivateVerifiedDrop/healthy'
damaged = 'PASS: TestPrivateVerifiedDrop/storage_error'
worker = 'PASS: TestWorkerRestore'
for label in ('current', *controls, 'restored'):
    with tempfile.TemporaryDirectory(dir=out) as tmp:
        work = Path(tmp)
        files = {str(repo / 'htfs/private_verified_drop_test.go'): str(fixture)}
        pattern = '^Test(PrivateVerifiedDrop|WorkerRestore)$'
        markers = [healthy, damaged, worker]
        if label in controls:
            before, after = controls[label]
            if original.count(before) != 1:
                raise SystemExit(f'Review the DropFile source binding for {label}')
            mutant = work / 'mutant.go'
            mutant.write_text(original.replace(before, after))
            files[str(source)] = str(mutant)
            if label == 'reject-valid':
                pattern = '^TestPrivateVerifiedDrop$'
                markers = ['FAIL: TestPrivateVerifiedDrop/healthy', damaged]
            else:
                markers = [healthy, damaged, 'FAIL: TestWorkerRestore', 'prefix=BASE']
        overlay = work / 'overlay.json'
        overlay.write_text(json.dumps({'Replace': files}))
        run = subprocess.run(
            ['go', 'test', '-count=1', '-run', pattern, '-v', '-overlay', str(overlay), './htfs'],
            cwd=repo, env={**os.environ, 'ROBOCORP_HOME': str(work / 'home'),
                           'TMPDIR': tmp, 'RCC_HOLOTREE_MODE': 'private'},
            stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
        log = out / (label + '.log')
        log.write_bytes(run.stdout)
        if run.returncode != int(label in controls) or any(m.encode() not in run.stdout for m in markers):
            raise SystemExit(f'{label}: inspect {log}')
