#!/usr/bin/env python3
"""Exercise a signed provider artifact across isolated publisher/consumer homes."""
import argparse
import json
import platform
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / 'robot_tests'))
from environment_signed_archive import library as signed
from qualify_rattler_local import prepare_channel
from profile_package_providers import sha


def publish_input(source):
    name = source.name
    if name not in ('robot.yaml', 'package.yaml'):
        raise RuntimeError('qualification requires package.yaml or robot.yaml with its environment configs')
    source.resolve(strict=True)
    staged = source.parent.resolve(strict=True) / name
    return ['--robot' if name == 'robot.yaml' else '--environment', str(staged)]


def evidence(output, phase, expected):
    try:
        value = json.loads(output)
    except (ValueError, TypeError) as error:
        raise RuntimeError(f'{phase}: missing JSON evidence') from error
    if not isinstance(value, dict) or value.get('skipped') or value.get('skipReason') or value.get('status') == 'skipped':
        raise RuntimeError(f'{phase}: unexpected or skipped evidence: {value}')
    for key, wanted in expected.items():
        if key not in value or type(value[key]) is not type(wanted) or value[key] != wanted:
            raise RuntimeError(f'{phase}: mismatched {key}: {value.get(key)!r}, expected {wanted!r}')
    return value


def acquire_evidence(output, digest, *, cold=False):
    value = evidence(output, 'acquire', {'artifactDigest': digest, 'trustAttachmentsConsumed': True})
    for key in ('path', 'materializationId', 'trustCarrierPath', 'cacheHit'):
        if not isinstance(value.get(key), str) or not value[key]:
            raise RuntimeError(f'acquire: missing {key}')
    if cold and value['cacheHit'] == 'local-materialization':
        raise RuntimeError(f"acquire: expected cold acquisition, got warm cacheHit={value['cacheHit']!r}")
    return value


def consumer_prefix(receipt, consumer):
    prefix = Path(receipt['path']).resolve(strict=True)
    consumer_root = consumer.resolve(strict=True)
    if prefix == consumer_root or not prefix.is_relative_to(consumer_root):
        raise RuntimeError(f'acquire: resolved prefix escapes consumer home: {prefix}')
    return prefix


def run(binary, arguments, environment, expected=0):
    try:
        return signed._run(binary, arguments, environment, expected)
    except subprocess.TimeoutExpired as error:
        raise RuntimeError(f'qualification command timed out: {arguments[:2]}') from error


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--rcc', type=Path, required=True)
    parser.add_argument('--environment', type=Path, required=True)
    parser.add_argument('--cache-home', type=Path, help='Prepared UV cache for a UV-owned runtime')
    parser.add_argument('--conda-cache', type=Path, help='Verified local Conda package archives')
    parser.add_argument('--publisher-home', type=Path)
    parser.add_argument('--wheel-dir', type=Path)
    parser.add_argument('--target')
    parser.add_argument('--scratch-parent', type=Path)
    args = parser.parse_args()
    binary = args.rcc.resolve()
    with tempfile.TemporaryDirectory(prefix='codex-provider-artifact-', dir=args.scratch_parent) as tmp:
        root = Path(tmp)
        provider_name = 'qualification-' + root.name.rsplit('-', 1)[-1]
        publisher, consumer = args.publisher_home or root / 'publisher', root / 'consumer'
        publisher.mkdir(exist_ok=True)
        consumer.mkdir()
        consumer_bin=root/'consumer-bin'/binary.name
        consumer_bin.parent.mkdir()
        shutil.copy2(binary, consumer_bin)
        if args.conda_cache:
            prepare_channel(publisher, args.conda_cache)
        for name in ('uv', 'uvpython') if args.cache_home else ():
            shutil.copytree(args.cache_home / name, publisher / name, symlinks=True)
        pubenv = signed.environment_artifact_process_environment(publisher)
        if args.wheel_dir:
            pubenv.update(PIP_NO_INDEX='1', UV_NO_INDEX='1', PIP_FIND_LINKS=str(args.wheel_dir),
                          UV_FIND_LINKS=str(args.wheel_dir), RCC_ENDPOINT_PYPI=args.wheel_dir.resolve().as_uri() + '/')
        conenv = signed.environment_artifact_process_environment(consumer, offline=True)
        manifest = args.environment.resolve(strict=True)
        publish_args = publish_input(manifest)
        carrier = root / 'trust'
        with (root / 'server.out').open('w+') as out, (root / 'server.err').open('w+') as err:
            server = subprocess.Popen([str(binary), 'cache', 'serve', '--json', '--root', str(root / 'provider')], env=pubenv, stdout=out, stderr=err)
            try:
                url = signed.wait_for_json_file(root / 'server.out')['url']
                run(binary, ['provider', 'add', provider_name, '--type', 'http', '--url', url, '--json'], pubenv)
                key, metadata_key = root / 'artifact.key', root / 'metadata.key'
                roots, metadata_roots = root / 'roots.json', root / 'metadata-roots.json'
                signed._write_private_key(key, signed.ARTIFACT_SEED)
                signed._write_private_key(metadata_key, signed.METADATA_SEED)
                signed._trust_roots(roots, signed.ARTIFACT_KEY_ID, signed.ARTIFACT_PUBLIC)
                signed._metadata_roots(metadata_roots, signed.METADATA_PUBLIC)
                result = run(binary, ['env', 'publish', *publish_args, '--provider', provider_name, '--trust-carrier', carrier, '--trust-carrier-type', 'filesystem', '--signing-key', key, '--signing-key-id', signed.ARTIFACT_KEY_ID, '--json'], pubenv)
                published = evidence(result.stdout, 'publish', {})
                digest = published.get('artifactDigest')
                if not isinstance(digest, str) or not digest.startswith('sha256:') or len(digest) != 71:
                    raise RuntimeError('publish: missing artifact digest')
                signed._install_metadata(binary, pubenv, digest, carrier, 1, metadata_key, [])
                archive = root / 'signed.rcca'
                signed._export(binary, pubenv, digest, provider_name, carrier, archive)
                archive_hash = sha(archive)
            except Exception as error:
                out.flush()
                err.flush()
                diagnostic = (root / 'server.err').read_text()
                raise RuntimeError(f'publication failed; cache server exit={server.poll()}, stderr={diagnostic}') from error
            finally:
                server.terminate()
                server.wait(timeout=10)
        state = root / 'metadata-state'
        acquire_args = signed._acquire_args(archive, digest, roots, metadata_roots, state)
        wrong_authority = root / 'wrong-metadata-roots.json'
        signed._metadata_roots(wrong_authority, signed.ARTIFACT_PUBLIC)
        rejected = signed._acquire_args(archive, digest, roots, wrong_authority, root / 'rejected-state')
        denial = run(consumer_bin, rejected, conenv, expected=None)
        if 'metadata-invalid' not in denial.stderr:
            raise RuntimeError(f'expected a metadata authority rejection: {denial.stderr}')
        receipt = acquire_evidence(run(consumer_bin, acquire_args, conenv).stdout, digest, cold=True)
        consumer_prefix(receipt, consumer)
        trust = receipt['trustCarrierPath']
        marker = root / 'executed'
        probe = ("import sys; from pathlib import Path; "
                 f"root=Path({receipt['path']!r}).resolve(strict=True); "
                 "p=Path(sys.executable).resolve(strict=True); "
                 "assert p.is_relative_to(root), (p,root); "
                 "assert Path(sys.prefix).resolve(strict=True).is_relative_to(root); ")
        if args.wheel_dir:
            probe += ("import zlib,provider_receipt; "
                     "assert provider_receipt.value == 306; assert zlib.ZLIB_RUNTIME_VERSION == '1.3.2'; "
                     )
        probe += f"Path({str(marker)!r}).write_text(str(p))"
        execution = run(consumer_bin, ['env', 'exec', '--artifact', digest, '--trust-carrier', trust, '--trust-carrier-type', 'filesystem', '--trust-roots', roots, '--metadata-trust-roots', metadata_roots, '--metadata-state', state, '--strict-remote', '--json', '--', 'python', '-I', '-c', probe], conenv)
        evidence(execution.stdout, 'execution', {'exitCode': 0})
        if not marker.is_file():
            raise RuntimeError('execution: interpreter probe marker missing')
        warm = acquire_evidence(run(consumer_bin, acquire_args, conenv).stdout, digest)
        evidence(json.dumps(warm), 'warm acquire', {'cacheHit': 'local-materialization',
                 'materializationId': receipt['materializationId'], 'path': receipt['path']})
        helper = binary.with_name('rcc-rattler-helper' + binary.suffix)
        print(json.dumps({'artifactDigest': digest, 'archiveSha256': archive_hash, 'rccSha256': sha(binary),
                          'helperSha256': sha(helper) if helper.is_file() else None,
                          'target': args.target or platform.platform(), 'inputKind': manifest.name,
                          'inputSha256': sha(manifest),
                          'wrongAuthorityExit': denial.returncode, 'acquire': receipt,
                          'execExitCode': 0, 'warmAcquire': warm}))


if __name__ == '__main__':
    main()
