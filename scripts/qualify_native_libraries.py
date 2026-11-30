#!/usr/bin/env python3
"""Offline Linux native-library regression using a local Conda package and wheel.

Requires verified cached Python 3.12.15 and uv 0.9.26 Conda archives plus a C
compiler. All generated state lives beneath --scratch, which the caller owns.
"""
import argparse
import hashlib
import io
import json
import os
from pathlib import Path
import platform
import shutil
import subprocess
import tarfile
import time
import sys
import zipfile

from profile_package_providers import prepare_profile_channel, sha

NAMES = ['librcc313_native.so.1', 'librcc313_dependency.so.1']
REPO = Path(__file__).resolve().parents[1]


def command(argv, env=None, cwd=None):
    return subprocess.run(list(map(str, argv)), env=env, cwd=cwd,
                          text=True, capture_output=True, timeout=600)


def must(argv, **kwargs):
    result = command(argv, **kwargs)
    if result.returncode:
        raise RuntimeError(f'{argv}: {result.stderr}\n{result.stdout}')
    return result.stdout


def fixtures(root):
    native = root / 'native'
    native.mkdir(exist_ok=True)
    source = REPO / 'conda/testdata/native_libraries'
    must(['cc', '-shared', '-fPIC', '-Wl,-soname,' + NAMES[1], source / 'dependency.c',
          '-o', native / NAMES[1]])
    must(['cc', '-shared', '-fPIC', '-Wl,-soname,' + NAMES[0], source / 'library.c',
          '-L' + str(native), '-l:' + NAMES[1], '-o', native / NAMES[0]])
    consumer = native / 'rcc313-consumer'
    must(['cc', source / 'consumer.c', '-L' + str(native), '-Wl,-rpath-link,' + str(native),
          '-l:' + NAMES[0], '-ldl', '-o', consumer])
    metadata = {name: must(['readelf', '-d', native / name]) for name in [*NAMES, consumer.name]}
    assert all('RUNPATH' not in value and 'RPATH' not in value for value in metadata.values())
    assert NAMES[0] in metadata[consumer.name] and NAMES[1] in metadata[NAMES[0]]
    (root / 'elf-metadata.json').write_text(json.dumps(metadata, indent=2))
    return native, consumer


def add_package(channel, native):
    subdir = {'x86_64': 'linux-64', 'aarch64': 'linux-aarch64'}[platform.machine()]
    folder = channel / subdir
    index = dict(name='rcc-native-fixture', version='1.0', build='0', build_number=0,
                 subdir=subdir, depends=[])
    files = {f'lib/{name}': (native / name).read_bytes() for name in NAMES}
    files['etc/conda/activate.d/rcc313.sh'] = b'export RCC313_ACTIVATION=fixture-activation\n'
    archive = folder / 'rcc-native-fixture-1.0-0.tar.bz2'
    with tarfile.open(archive, 'w:bz2') as out:
        contents = dict(files)
        contents['info/index.json'] = json.dumps(index).encode()
        contents['info/files'] = ('\n'.join(files) + '\n').encode()
        for name, body in contents.items():
            entry = tarfile.TarInfo(name)
            entry.size, entry.mode, entry.mtime = len(body), 0o644, 0
            out.addfile(entry, io.BytesIO(body))
    repodata = folder / 'repodata.json'
    records = json.loads(repodata.read_text())
    records['packages'][archive.name] = dict(index, sha256=sha(archive),
                                            md5=hashlib.md5(archive.read_bytes()).hexdigest(),
                                            size=archive.stat().st_size)
    repodata.write_text(json.dumps(records))


def add_wheel(home, consumer):
    wheels = home / 'wheels'
    wheels.mkdir(exist_ok=True)
    tag = 'linux_' + platform.machine()
    dist = 'rcc_native_consumer-1.1.dist-info'
    probe = '''import json,os,pathlib,subprocess
out=subprocess.check_output(['rcc313-consumer'],text=True).splitlines()
paths=[str(pathlib.Path(p).resolve(strict=True)) for p in out[1:]]
prefix=pathlib.Path(os.environ['CONDA_PREFIX']).resolve(strict=True)
assert out[0]=='313' and len(paths)==2
assert all(pathlib.Path(p).is_relative_to(prefix) for p in paths),paths
print(json.dumps({'paths':paths,'activation':os.getenv('RCC313_ACTIVATION','absent'),'prefix':str(prefix)}))
'''
    files = {'rcc_native_probe.py': probe.encode(),
             'rcc_activation_probe.py': b"import os; print('activation='+os.getenv('RCC313_ACTIVATION','absent'))\n",
             dist + '/METADATA': b'Metadata-Version: 2.1\nName: rcc-native-consumer\nVersion: 1.1\n',
             dist + '/WHEEL': f'Wheel-Version: 1.0\nRoot-Is-Purelib: false\nTag: py3-none-{tag}\n'.encode(),
             'rcc_native_consumer-1.1.data/scripts/rcc313-consumer': consumer.read_bytes()}
    files[dist + '/RECORD'] = ''.join(name + ',,\n' for name in [*files, dist + '/RECORD']).encode()
    with zipfile.ZipFile(wheels / f'rcc_native_consumer-1.1-py3-none-{tag}.whl', 'w') as wheel:
        for name, data in files.items():
            item = zipfile.ZipInfo(name)
            item.external_attr = (0o100755 if name.endswith('/rcc313-consumer') else 0o100644) << 16
            wheel.writestr(item, data)


def manifest(provider, opt_in, post=True):
    policy = '  linux-native-libraries: [' + ', '.join(NAMES) + ']\n' if opt_in else ''
    return ('dependencies: rcc-provider-plan-v1\nrcc:\n  schema-version: 1\n' + policy +
            '  layers:\n    - provider: ' + provider + '\n      channels: [local]\n'
            '      packages: [python=3.12.15, uv=0.9.26, rcc-native-fixture=1.0]\n'
            '    - provider: uv\n      packages: [rcc-native-consumer==1.1]\n' +
            ('rccPostInstall:\n  - rcc313-consumer\n  - python -c "import os; print(\'activation=\'+os.getenv(\'RCC313_ACTIVATION\',\'absent\'))"\n' if post else ''))


def run_case(root, channel, consumer, binary, provider, opt_in, label, host=None):
    case = root / label
    case.mkdir(exist_ok=True)
    home = case / 'home'
    home.mkdir(exist_ok=True)
    if not (home / 'channel').exists():
        (home / 'channel').symlink_to(channel, target_is_directory=True)
    add_wheel(home, consumer)
    environment_file = case / 'conda.yaml'
    environment_file.write_text(manifest(provider, opt_in))
    (case / 'robot.yaml').write_text('tasks:\n  probe:\n    shell: python -m rcc_native_probe\n'
                                   'environmentConfigs: [conda.yaml]\nartifactsDir: output\nPATH:\nPYTHONPATH:\n')
    env = {key: value for key, value in os.environ.items() if not key.startswith('LD_') and key != 'GLIBC_TUNABLES'}
    env.update(ROBOCORP_HOME=str(home), HOME=str(case), TMPDIR=str(case),
               PIP_NO_INDEX='1', UV_NO_INDEX='1', UV_FIND_LINKS=str(home / 'wheels'),
               RCC_ENDPOINT_PYPI=(home / 'wheels').as_uri() + '/')
    if host:
        env['LD_LIBRARY_PATH'] = str(host)
    result = dict(binarySHA256=sha(binary), provider=provider, optIn=opt_in, phases={})
    for phase in ('cold', 'warm'):
        start = time.perf_counter()
        proc = command([binary, 'holotree', 'variables', environment_file, '--json', '--no-retry-build'], env=env)
        result['phases'][phase] = dict(exit=proc.returncode, seconds=time.perf_counter() - start)
        (case / f'{phase}.stdout').write_text(proc.stdout)
        (case / f'{phase}.stderr').write_text(proc.stderr)
        if proc.returncode:
            if opt_in or host:
                raise RuntimeError(f'{label} {phase} failed; see {case}')
            assert NAMES[0] in proc.stderr + proc.stdout, proc.stderr
            break
        variables = json.loads(proc.stdout)
        if isinstance(variables, list):
            variables = {entry['key']: entry['value'] for entry in variables}
        prefix = Path(variables['CONDA_PREFIX'])
        for name in NAMES:
            assert sha(prefix / 'lib' / name) == sha(channel.parent / 'native' / name)
        if host:
            actual = must([prefix / 'bin/rcc313-consumer'], env=env).splitlines()[1:]
            assert all(Path(path).resolve().is_relative_to(host) for path in actual)
            result['hostResolution'] = actual
        else:
            task = command([binary, 'run', '-r', case / 'robot.yaml', '-t', 'probe'], env=env)
            (case / f'{phase}-task.stdout').write_text(task.stdout)
            (case / f'{phase}-task.stderr').write_text(task.stderr)
            if task.returncode:
                raise RuntimeError(f'{label} {phase} task failed; see {case}')
            result['phases'][phase]['taskExit'] = task.returncode
            result['prefix'] = str(prefix)
    return result, home, environment_file, env


def qualify_artifact(root, binary, baseline):
    sys.path.insert(0, str(REPO / 'robot_tests'))
    from environment_signed_archive import library as signed
    case = root / 'candidate-rattler'
    pubenv = signed.environment_artifact_process_environment(case / 'home')
    pubenv.update(HOME=str(case), TMPDIR=str(case), PIP_NO_INDEX='1', UV_NO_INDEX='1',
                  UV_FIND_LINKS=str(case / 'home/wheels'),
                  RCC_ENDPOINT_PYPI=(case / 'home/wheels').as_uri() + '/')
    work = root / 'artifact'
    work.mkdir(exist_ok=True)
    carrier, key, metadata_key = work / 'trust', work / 'artifact.key', work / 'metadata.key'
    roots, metadata_roots = work / 'roots.json', work / 'metadata-roots.json'
    signed._write_private_key(key, signed.ARTIFACT_SEED)
    signed._write_private_key(metadata_key, signed.METADATA_SEED)
    signed._trust_roots(roots, signed.ARTIFACT_KEY_ID, signed.ARTIFACT_PUBLIC)
    signed._metadata_roots(metadata_roots, signed.METADATA_PUBLIC)
    archive = work / 'signed.rcca'
    if not archive.exists():
        published = signed._run(binary, ['env', 'publish', '--robot', case / 'robot.yaml',
            '--provider', 'local', '--trust-carrier', carrier, '--trust-carrier-type', 'filesystem',
            '--signing-key', key, '--signing-key-id', signed.ARTIFACT_KEY_ID, '--json'], pubenv)
        digest = json.loads(published.stdout)['artifactDigest']
        signed._install_metadata(binary, pubenv, digest, carrier, 1, metadata_key, [])
        archive = work / 'signed.rcca'
        signed._export(binary, pubenv, digest, 'local', carrier, archive)
    with zipfile.ZipFile(archive) as entries:
        manifest = json.loads(entries.read('rcc-environment/manifest.json'))
    digest = manifest['artifactDigest']
    assert manifest['requirements']['requiredFeatures'] == ['linux-native-library-search-v1']
    home, state = work / 'consumer', work / 'metadata-state'
    home.mkdir(exist_ok=True)
    env = signed.environment_artifact_process_environment(home, offline=True)
    env.update(HOME=str(home), TMPDIR=str(work))
    acquire = signed._acquire_args(archive, digest, roots, metadata_roots, state)
    # A released reader must reject the execution feature before admission.
    oldhome = work / 'old-reader'
    oldhome.mkdir(exist_ok=True)
    oldenv = signed.environment_artifact_process_environment(oldhome, offline=True)
    oldenv.update(HOME=str(oldhome), TMPDIR=str(work))
    old = signed._run(baseline, acquire, oldenv, expected=None)
    (work / 'old-reader.stderr').write_text(old.stderr)
    assert 'unsupported manifest requirements' in old.stderr, old.stderr
    receipt = json.loads(signed._run(binary, acquire, env).stdout)
    prefix = Path(receipt['path'])
    assert not prefix.is_relative_to(case)
    marker = work / 'resolution.json'
    program = ("import runpy,contextlib; "
               f"f=open({str(marker)!r},'w'); "
               "ctx=contextlib.redirect_stdout(f); ctx.__enter__(); "
               "runpy.run_module('rcc_native_probe'); f.flush()")
    execution = signed._run(binary, ['env', 'exec', '--artifact', digest,
        '--trust-carrier', receipt['trustCarrierPath'], '--trust-carrier-type', 'filesystem',
        '--trust-roots', roots, '--metadata-trust-roots', metadata_roots,
        '--metadata-state', state, '--strict-remote', '--json', '--', 'python', '-c', program], env)
    assert json.loads(execution.stdout)['exitCode'] == 0
    resolution = json.loads(marker.read_text())
    assert all(Path(path).is_relative_to(prefix) for path in resolution['paths'])
    assert resolution['activation'] == 'fixture-activation'
    warm = json.loads(signed._run(binary, acquire, env).stdout)
    assert warm['cacheHit'] == 'local-materialization'
    assert warm['materializationId'] == receipt['materializationId']
    result = dict(artifactDigest=digest, archiveSHA256=sha(archive), requiredFeatures=manifest['requirements']['requiredFeatures'],
                  oldReaderExit=old.returncode, acquired=receipt, resolution=resolution,
                  execution=json.loads(execution.stdout), warmCacheHit=warm['cacheHit'])
    (work / 'receipt.json').write_text(json.dumps(result, indent=2) + '\n')
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--baseline', type=Path, required=True)
    parser.add_argument('--candidate', type=Path)
    parser.add_argument('--cache', type=Path, required=True)
    parser.add_argument('--scratch', type=Path, required=True)
    parser.add_argument('--artifact', action='store_true', help='Qualify signed export/acquire/exec after candidate cases')
    parser.add_argument('--cases', nargs='+', help='Run only selected case names using retained fixture inputs')
    args = parser.parse_args()
    root = args.scratch.resolve()
    root.mkdir(exist_ok=True)
    if shutil.disk_usage(root).free < 20 * 1024**3:
        parser.error("scratch filesystem needs at least 20 GiB free; use disk-backed TMPDIR, not tmpfs")
    native, consumer = root / 'native', root / 'native/rcc313-consumer'
    channel = root / 'channel'
    if not consumer.exists():
        native, consumer = fixtures(root)
    if not channel.exists():
        channel, _ = prepare_profile_channel(root, args.cache)
        add_package(channel, native)
    receipt = root / 'receipt.json'
    results = json.loads(receipt.read_text()) if receipt.exists() else {}
    def record(name, binary, provider, opt_in, host=None):
        if args.cases and name not in args.cases:
            return
        results[name] = run_case(root, channel, consumer, binary, provider, opt_in, name, host)[0]
        receipt.write_text(json.dumps(results, indent=2) + '\n')
    for provider in ('rattler', 'micromamba'):
        name = 'baseline-' + provider
        record(name, args.baseline.resolve(), provider, False)
        name = 'host-present-' + provider
        record(name, args.baseline.resolve(), provider, False, host=native)
        if args.candidate:
            name = 'candidate-' + provider
            record(name, args.candidate.resolve(), provider, True)
    if args.artifact:
        if not args.candidate:
            parser.error('--artifact requires --candidate')
        results['artifact'] = qualify_artifact(root, args.candidate.resolve(), args.baseline.resolve())
    (root / 'receipt.json').write_text(json.dumps(results, indent=2) + '\n')
    print(json.dumps(results, indent=2))


if __name__ == '__main__':
    main()
