#!/usr/bin/env python3
"""Bundle pinned official native amd64 aMule; never install a system service."""
import hashlib, pathlib, platform, shutil, subprocess, tarfile, urllib.request
root=pathlib.Path(__file__).resolve().parents[1]
if platform.system()!='Linux' or platform.machine() not in ('x86_64','aarch64','arm64'):raise SystemExit('Linux amd64 build host required')
cache=root/'.cache/amule';cache.mkdir(parents=True,exist_ok=True)
is_arm=platform.machine() in ('aarch64','arm64')
archive=cache/('aMule-3.2.0-Linux-arm64-static.tar.gz' if is_arm else 'aMule-3.2.0-Linux-x64-static.tar.gz')
sha='f78bbe4b2dd765a02c267ef36be4970e1d3c0d2e02b86727f188e3e4042d3567'
if is_arm:sha='8348f84aa074d5b53518077882c04164a76fa81eb9842365ab4298e65427d0b1'
if not archive.exists() or hashlib.sha256(archive.read_bytes()).hexdigest()!=sha:
    with urllib.request.urlopen('https://github.com/amule-org/amule/releases/download/3.2.0/'+archive.name,timeout=120) as r,archive.open('wb') as f:shutil.copyfileobj(r,f)
if hashlib.sha256(archive.read_bytes()).hexdigest()!=sha:raise SystemExit('Official aMule checksum mismatch')
unpack=cache/'unpack';unpack.mkdir(exist_ok=True)
with tarfile.open(archive) as t:t.extractall(unpack,filter='data')
runtime=root/'.cache/amule-runtime';runtime.mkdir(exist_ok=True)
for name in ['amuled','amuleapi']:
    matches=list(unpack.rglob(name))
    if len(matches)!=1:raise SystemExit('Unexpected official archive layout: '+name)
    dest=runtime/name;shutil.copy2(matches[0],dest);dest.chmod(0o755)
    subprocess.run(['file',dest],check=True)
    def version(args):
        result=subprocess.run(args,capture_output=True,text=True)
        print(result.stdout,flush=True)
        if result.returncode not in (0,255) or '3.2.0' not in result.stdout:raise SystemExit('Official aMule version probe failed: '+result.stderr)
    # wxBase's amuled --version intentionally exits -1 (255). Validate output too.
    version([dest,'--version'])
    if not is_arm:
        subprocess.run(['python3',root/'scripts/check-x86-baseline.py',dest],check=True)
        version(['qemu-x86_64','-cpu','qemu64',dest,'--version'])
    else:
        version(['qemu-aarch64','-cpu','cortex-a53',dest,'--version'])
licenses=list(unpack.rglob('COPYING*'))+list(unpack.rglob('LICENSE*'))
for i,p in enumerate(licenses):
    if p.is_file():shutil.copy2(p,runtime/('LICENSE-'+str(i)+'.txt'))
if not licenses:
    with urllib.request.urlopen('https://raw.githubusercontent.com/amule-org/amule/3.2.0/COPYING',timeout=60) as r:(runtime/'COPYING').write_bytes(r.read())
(runtime/'SOURCE.txt').write_text('aMule 3.2.0 — GNU GPL v2\nhttps://github.com/amule-org/amule/tree/3.2.0\nhttps://github.com/amule-org/amule/releases/download/3.2.0/aMule-3.2.0-src.tar.gz\n'+sha+'  '+archive.name+'\n')
print('Official amd64 aMule runtime bundled')

