#!/usr/bin/env python3
"""Summarize validated samples from one historical RCC comparison into JSON."""
import argparse
import hashlib
import json
from pathlib import Path
import re
import statistics


def digest(value):
    return hashlib.sha256(value).hexdigest()


def spread(values):
    return dict(n=len(values), min=min(values), median=statistics.median(values), max=max(values))


def inspect_profile(directory, receipt):
    profile = directory / 'cpu.pprof'
    actual = digest(profile.read_bytes())
    if actual != receipt['sha256']:
        raise ValueError(f'CPU profile digest mismatch at {profile}')
    result = {'sha256': actual, 'cpu_samples': receipt['cpu_samples']}
    for kind in ('flat', 'cumulative'):
        lines = (directory / f'pprof-{kind}.stdout').read_text().splitlines()
        rows = [line.strip() for line in lines if re.match(r'^\s*\S+\s+[\d.]+%\s+[\d.]+%\s+', line)]
        if not rows:
            raise ValueError(f'missing {kind} CPU attribution at {directory}')
        result[kind] = rows[:5]
    return result


def summarize(root):
    receipt = json.loads((root / 'receipt.json').read_text())
    groups, inventory, profiles, invalid = {}, {}, {}, []
    for sample in receipt['samples']:
        origin = 'seeded' if sample['seeded'] else 'cold'
        relative = Path(sample['case'], sample['mode'], str(sample['run']), origin)
        for phase in sample['phases']:
            name = str(relative / phase['phase'])
            directory = root / name
            checks = phase.get('inventory_checks', [])
            if phase['exit'] or len(checks) != 2 or any(check['exit'] for check in checks):
                invalid.append({'phase': name, 'exit': phase['exit'], 'reason': phase.get('stop_reason') or 'incomplete validation'})
                continue
            if (directory / 'imports.stdout').read_text().strip() != 'imports ok':
                raise ValueError(f'absent import success at {name}')
            files = json.loads((directory / 'installed.json').read_text())
            conda = sorted((r['name'], r['version'], r['build'], r['sha256']) for r in files['conda'])
            pip = sorted((r['name'].lower(), r['version']) for r in json.loads((directory/'pip-list.stdout').read_text()))
            key = digest(json.dumps([conda, pip], separators=(',', ':')).encode())
            entry = inventory.setdefault(key, {'conda_count': len(conda), 'python_distributions':len(pip),
                                               'phases': [], 'file_counts': [], 'file_bytes': [], 'scripts': []})
            entry['phases'].append(name)
            entry['file_counts'].append(files['file_count'])
            entry['file_bytes'].append(files['file_bytes'])
            if files['link_scripts'] not in entry['scripts']:
                entry['scripts'].append(files['link_scripts'])
            if sample['mode'] == 'profiled':
                profiles[name] = inspect_profile(directory, phase['cpu_profile'])
            elif sample['mode'] == 'unprofiled':
                slot = groups.setdefault('/'.join([sample['case'], origin, phase['phase']]), {})
                for field in ('seconds', 'user_seconds', 'system_seconds', 'wait4_maxrss_kib'):
                    slot.setdefault(field, []).append(phase[field])
                previous = None
                progress = re.findall(r'Progress:\s*(\d+)/15\s+v\S+\s+([\d.]+)s',
                                      (directory / 'rcc.stderr').read_text(errors='replace'))
                for step, delta in progress:
                    if previous is not None:
                        slot.setdefault(f'progress_{previous}_to_{step}_seconds', []).append(float(delta))
                    previous = step
    for entry in inventory.values():
        for field in ('file_counts','file_bytes'):
            entry[field] = spread(entry[field])
    return {'fixture_sha256':receipt['fixture_sha256'], 'binary_sha256': receipt['binaries'],
            'failure':receipt.get('failure'), 'incomplete':invalid, 'inventories':inventory,
            'unprofiled':{k:{metric:spread(v) for metric,v in row.items()} for k,row in groups.items()},
            'cpu_profiles':profiles, 'pprof_scope':'RCC process CPU; no heap, allocation or child-process samples',
            'rss_scope':'Linux wait4 ru_maxrss in KiB; not a summed process-tree peak'}


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('root', type=Path)
    print(json.dumps(summarize(parser.parse_args().root), indent=2))
