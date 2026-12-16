"""Offline five-target fixture. Only the Linux x86_64 payload is executable."""
import hashlib, io, json, os, subprocess, sys, tarfile
from pathlib import Path

TARGETS = {"linux-64": "__glibc >=2.17", "linux-aarch64": "__archspec 1 aarch64",
           "osx-64": "__osx >=10.15", "osx-arm64": "__osx >=11", "win-64": "__win >=10"}

def frozen(root):
    root.mkdir(exist_ok=True,parents=True)
    channel=root/"channel"
    for target in [*TARGETS, "noarch"]:
        folder=channel/target
        folder.mkdir(exist_ok=True,parents=True)
        packages={}
        for n in ([0] if target=="noarch" else [0,1]):
            name="leaf" if target=="noarch" else "probe"
            record=dict(name=name,version="1",build=f"h_{n}",build_number=n,subdir=target,
                        depends=[] if name=="leaf" else ["leaf ==1",TARGETS[target]])
            if name=="leaf": record["noarch"]="generic"
            else: record["constrains"]=["leaf >=1"]
            file=folder/f"{name}-1-h_{n}.tar.bz2"
            key=f"share/{name}"
            data=f"{target}-{n}".encode()
            if target=="linux-64":
                key="bin/probe"
                subprocess.run(["cc","-x","c","-","-o",root/"native"],input=b'#include <stdio.h>\nint main(int n,char **v){if(n==2) fputs(v[1],stdout);return n!=2;}',check=True)
                data=(root/"native").read_bytes()
            paths={"paths_version":1,"paths":[{"_path":key,"path_type":"hardlink","size_in_bytes":len(data),
                   "sha256":hashlib.sha256(data).hexdigest()}]}
            with tarfile.open(file,"w:bz2") as tar:
                for path,body in [(key,data),("info/index.json",json.dumps(record).encode()),
                                  ("info/paths.json",json.dumps(paths).encode()),("info/files",(key+"\n").encode())]:
                    item=tarfile.TarInfo(path)
                    item.size=len(body)
                    item.mode=0o755 if path.startswith("bin/") else 0o644
                    tar.addfile(item,io.BytesIO(body))
            record.update(size=file.stat().st_size,sha256=hashlib.sha256(file.read_bytes()).hexdigest())
            packages[file.name]=record
        (folder/"repodata.json").write_text(json.dumps(dict(info={"subdir":target},packages=packages,repodata_version=1)))
    (channel/"channeldata.json").write_text("{}")
    (root/"conda.yaml").write_text("dependencies: rcc-provider-plan-v1\nrcc:\n  schema-version: 1\n  layers:\n    - provider: rattler\n      channels: [local]\n      packages: [probe=1]\n")
    (root/"robot.yaml").write_text("tasks:\n  Probe:\n    shell: probe locked-ok\nenvironmentConfigs: [conda.yaml]\nartifactsDir: output\nPATH: []\nPYTHONPATH: []\n")
    return channel

def check(helper,root):
    channel=frozen(root)
    for target in TARGETS:
        request=dict(protocol=2,operation='resolve',prefix=str(root/'prefix'),cache=str(root/'cache'),
                     platform=target,channels=[str(channel)],packages=['probe=1'])
        def invoke(req,expect=True,args=('dependency-lock',)):
            result=subprocess.run([helper,*args],text=True,input=json.dumps(req),capture_output=True)
            assert (result.returncode==0)==expect,(target,result.stderr)
            return result.stdout
        doc=invoke(request)
        assert invoke(request)==doc and not (root/'prefix').exists()
        for subdir,name in [(target,'probe-1-h_1.tar.bz2'),('noarch','leaf-1-h_0.tar.bz2')]:
            assert name in doc and hashlib.sha256((channel/subdir/name).read_bytes()).hexdigest() in doc
        assert 'probe-1-h_0' not in doc
        invoke(dict(request,packages=['probe=2']),False)
        invoke(dict(request,operation='check',lock=doc),target=='linux-64')
        invoke(dict(request,operation='install',lock=doc,protocol=1),False,())
        if target=='linux-64': native=dict(request,operation='install',lock=doc)
        else: invoke(dict(request,operation='install',lock=doc),False)
        print(target,hashlib.sha256(doc.encode()).hexdigest(),flush=True)
    for repodata in channel.glob('*/repodata.json'):repodata.rename(repodata.with_suffix('.off'))
    invoke(request,False)
    invoke(native)
    assert subprocess.check_output([root/'prefix/bin/probe','locked-ok'])==b'locked-ok'
    invoke(native,False)
    archive=channel/'linux-64/probe-1-h_1.tar.bz2'
    saved=archive.read_bytes()
    archive.write_bytes(b"bad")
    invoke(dict(native,operation='check'),False)
    archive.unlink()
    invoke(dict(native,operation='check'),False)
    archive.write_bytes(saved)
    for repodata in channel.glob('*/repodata.off'):repodata.rename(repodata.with_suffix('.json'))
    print('native replay without repodata, ownership and archive rejection passed')

if __name__=='__main__': check(Path(sys.argv[1]).resolve(),Path(sys.argv[2]).resolve())
