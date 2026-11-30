"""Compare offline synthetic post-link behavior: python link_script_policy.py MAMBA HELPER."""
import hashlib
import io
import json
import os
from pathlib import Path
import subprocess
import sys
import tarfile
import tempfile


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def main(mamba, helper, root):
    channel = root / 'channel' / 'linux-64'
    channel.mkdir(parents=True)
    (root / 'channel' / 'noarch').mkdir()
    record = dict(name='ucx', version='1', build='0', build_number=0, depends=[], subdir='linux-64')
    files = {'bin/.ucx-post-link.sh': b'#!/bin/sh\nprintf marker > "$PREFIX/post-link-marker"\n',
             'share/ucx-payload': b'synthetic\n'}
    archive = channel / 'ucx-1-0.tar.bz2'
    with tarfile.open(archive, 'w:bz2') as tar:
        for name, body in {**files, 'info/files': ('\n'.join(files) + '\n').encode(),
                           'info/index.json': json.dumps(record).encode()}.items():
            item = tarfile.TarInfo(name)
            item.size, item.mode = len(body), 0o755 if name.endswith('.sh') else 0o644
            tar.addfile(item, io.BytesIO(body))
    record.update(size=archive.stat().st_size, sha256=digest(archive), md5=hashlib.md5(archive.read_bytes()).hexdigest())
    for subdir, packages in [('linux-64', {archive.name: record}), ('noarch', {})]:
        (root/'channel'/subdir/'repodata.json').write_text(json.dumps(dict(info=dict(subdir=subdir), packages=packages, repodata_version=1)))
    version = subprocess.check_output([mamba, '--version'], text=True).strip()
    assert version == '2.10.0', version
    env = dict(os.environ, HOME=str(root), MAMBA_ROOT_PREFIX=str(root/'mamba-root'))
    subprocess.run([mamba, 'create', '-y', '-p', str(root/'mamba'), '-c', str(root/'channel'), '--override-channels', 'ucx=1'], env=env, check=True, stdout=subprocess.DEVNULL)
    request = dict(protocol=1, prefix=str(root/'rattler'), cache=str(root/'cache'), platform='linux-64', channels=[str(root/'channel')], packages=['ucx=1'])
    subprocess.run([helper], input=json.dumps(request), text=True, check=True)
    result = {}
    for arm in ('mamba', 'rattler'):
        prefix = root/arm
        meta = json.loads((prefix/'conda-meta/ucx-1-0.json').read_text())
        assert meta['sha256'] == record['sha256']
        assert (prefix/'share/ucx-payload').read_bytes() == files['share/ucx-payload']
        assert (prefix/'bin/.ucx-post-link.sh').read_bytes() == files['bin/.ucx-post-link.sh']
        result[arm] = dict(inventory=[meta['name'], meta['version'], meta['build'], meta['sha256']], marker=(prefix/'post-link-marker').exists())
    assert result['mamba']['marker'] and not result['rattler']['marker'], result
    print(json.dumps(dict(mamba_version=version, mamba_sha256=digest(mamba), helper_sha256=digest(helper), archive_sha256=digest(archive), results=result), sort_keys=True))


if __name__ == '__main__':
    with tempfile.TemporaryDirectory(prefix='rcc-link-policy-') as tmp:
        main(Path(sys.argv[1]).resolve(strict=True), Path(sys.argv[2]).resolve(strict=True), Path(tmp))
