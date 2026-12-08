#!/usr/bin/env python3
"""Native ARM64 experimental FPK; no Xunlei SDK or credentials."""
import hashlib,io,json,os,pathlib,platform,re,shutil,struct,subprocess,tarfile
root=pathlib.Path(__file__).resolve().parents[1]
if platform.system()!='Linux' or platform.machine() not in ('aarch64','arm64'):raise SystemExit('Native Linux ARM64 build host required')
work=root/'.fpk-work-arm64/com.download.moxyis';dist=root/'dist/arm64';dist.mkdir(parents=True,exist_ok=True)
def run(args,**kw):subprocess.run([str(x) for x in args],check=True,cwd=root,**kw)
run(['python3','scripts/bundle-aria2.py',root/'.cache/aria2-runtime'])
run(['python3','scripts/bundle-amule.py'])
qb=root/'.cache/qbittorrent-runtime'
if os.environ.get('QB_RUNTIME_CACHE_VERIFIED')!='true':run(['python3','scripts/build-qbittorrent.py'])
assert json.loads((qb/'SOURCE.json').read_text())==json.loads((root/'scripts/qbittorrent-sources.json').read_text())
env=dict(os.environ,CGO_ENABLED='0',AMULE_TEST_BINARY=str(root/'.cache/amule-runtime/amuled'),QBITTORRENT_TEST_BINARY=str(qb/'qbittorrent-nox'),ARIA2_TEST_BINARY=str(root/'.cache/aria2-runtime/aria2c'))
run(['go','test','./...'],env=env);run(['go','vet','./...'],env=env)
run(['npm','ci','--prefix','frontend','--no-audit','--no-fund']);run(['npm','run','build','--prefix','frontend'])
if work.parent.exists():shutil.rmtree(work.parent)
work.parent.mkdir()
subprocess.run(['fnpack','create','com.download.moxyis'],cwd=work.parent,check=True)
for name in ['config','i18n','wizard']:shutil.copytree(root/name,work/name,dirs_exist_ok=True)
for name in ['main','install_init','install_callback','upgrade_init','upgrade_callback','uninstall_init','uninstall_callback','config_init','config_callback']:shutil.copy2(root/'cmd'/name,work/'cmd'/name)
for name in ['ICON.PNG','ICON_256.PNG']:shutil.copy2(root/name,work/name)
s=(root/'manifest').read_text().replace('platform=x86','platform=arm').replace('version=1.0.7','version=1.0.8')
(work/'manifest').write_text(s)
for f in (work/'wizard').iterdir():
 if f.is_file() and not json.loads(f.read_text()):f.unlink()
server=work/'app/server';server.mkdir(parents=True,exist_ok=True)
shutil.copytree(root/'app/ui',work/'app/ui',dirs_exist_ok=True)
shutil.copytree(root/'internal/app/web',work/'app/www',dirs_exist_ok=True)
for src,dst in [('aria2-runtime','aria2'),('amule-runtime','amule'),('qbittorrent-runtime','qbittorrent')]:shutil.copytree(root/'.cache'/src,server/dst)
run(['go','build','-trimpath','-ldflags=-s -w','-o',server/'fnsdownload-arm64','./cmd/fnsdownload'],env=env)
probe=(root/'scripts/test-baseline-startup.py').read_text().replace('qemu-x86_64','qemu-aarch64').replace('qemu64','cortex-a53')
probePath=root/'.cache/test-arm64-startup.py';probePath.write_text(probe)
run(['python3',probePath,server/'fnsdownload-arm64'])
for p in (work/'cmd').iterdir():
 if p.is_file():p.write_text(p.read_text().replace('fnsdownload-amd64','fnsdownload-arm64').replace('[[ "$(uname -m)" == "x86_64" || "$(uname -m)" == "amd64" ]]','[[ "$(uname -m)" == "aarch64" || "$(uname -m)" == "arm64" ]]').replace('Only x86_64 fnOS supported.','Only ARM64 fnOS supported.'));p.chmod(0o755)
# ARM is distinct from 32-bit ARM. Do not accept a 32-bit kernel.
(work/'cmd/install_init').write_text("#!/usr/bin/env bash\nset -euo pipefail\ncase \"$(uname -m)\" in aarch64|arm64) ;; *) echo 'Requires 64-bit ARM fnOS' >&2; exit 1;; esac\n")
(work/'cmd/install_init').chmod(0o755)
required=['server/fnsdownload-arm64','server/aria2/aria2c','server/amule/amuled','server/amule/amuleapi','server/qbittorrent/qbittorrent-nox']
versions=[]
for p in (work/'app').rglob('*'):
 if not p.is_file():continue
 b=p.read_bytes()
 if b[:4]==b'\x7fELF':
  assert b[4]==2 and struct.unpack_from('<H',b,18)[0]==183, 'Wrong architecture: '+str(p)
  versions += [tuple(map(int,m.split(b'.'))) for m in re.findall(rb'GLIBC_([0-9]+\.[0-9]+)',b)]
minimum='.'.join(map(str,max(versions)))
for name in ['aria2/aria2c','qbittorrent/qbittorrent-nox']:
 envProbe=dict(os.environ,LD_LIBRARY_PATH=str((server/name).parent/'lib'),QT_PLUGIN_PATH=str((server/name).parent/'plugins'))
 run(['qemu-aarch64','-cpu','cortex-a53',server/name,'--version'],env=envProbe)
# Reject unsupported libc before installation rather than crashing the engines.
f=work/'cmd/install_init'
f.write_text(f.read_text()+"current=$(getconf GNU_LIBC_VERSION | awk '{print $2}')\n[[ $(printf '%s\\n' \""+minimum+"\" \"$current\" | sort -V | head -n1) == \""+minimum+"\" ]] || { echo 'This ARM64 test build requires glibc >= "+minimum+"' >&2; exit 1; }\n")
for name in required:
 p=work/'app'/name;p.chmod(0o755)
assert not list((work/'app').rglob('libdk.so')) and not list((work/'app').rglob('thunder-auth.secret'))
subprocess.run(['fnpack','build','--nosign'],cwd=work,check=True)
package=next(work.glob('*.fpk'));out=dist/'com.download.moxyis-1.0.8-arm64.fpk';shutil.copy2(package,out)
with tarfile.open(out,'r:gz') as t:
 assert 'platform' in t.extractfile('manifest').read().decode()
 payload=t.extractfile('app.tgz').read()
 for m in t:
  if m.name.startswith('cmd/') and m.isfile():assert m.mode&0o111==0o111, 'Non-executable lifecycle entry: '+m.name
with tarfile.open(fileobj=io.BytesIO(payload),mode='r:gz') as t:
 for n in required:assert t.getmember(n).mode&0o111==0o111
 assert not any(m.name.endswith(('libdk.so','thunder-auth.secret')) for m in t)
(dist/'SHA256SUMS.txt').write_text(hashlib.sha256(out.read_bytes()).hexdigest()+'  '+out.name+'\n')
(dist/'build-info.txt').write_text('VERSION=1.0.8\nARCH=arm64\nXUNLEI=excluded\nPHYSICAL_NAS_VALIDATION=pending\nGLIBC_MIN='+minimum+'\nGO_TEST=passed\nGO_VET=passed\nNATIVE_ENGINE_ISOLATION_TESTS=passed\n')
print('ARM64 test package complete; physical NAS validation pending; glibc >=',minimum)

