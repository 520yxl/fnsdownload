#!/usr/bin/env python3
"""Exercise the actual uninstall wizard dispatch without deleting NAS data."""
import json, os, pathlib, shutil, subprocess, tempfile

ROOT=pathlib.Path(__file__).resolve().parent.parent
with tempfile.TemporaryDirectory(prefix='uninstall-',dir=ROOT/'.cache') as tmp:
    base=pathlib.Path(tmp)
    commands=base/'cmd';commands.mkdir()
    target=base/'target';(target/'server').mkdir(parents=True)
    state=base/'vol1/@appdata/com.download.moxyis';state.mkdir(parents=True)
    for name in ['main','uninstall_init','uninstall_callback']:
        p=commands/name;p.write_text((ROOT/'cmd'/name).read_text(),newline='\n');p.chmod(0o755)
    trace=base/'cleanup-called'
    binary=target/'server/fnsdownload-amd64'
    binary.write_text('#!/usr/bin/env bash\n[[ "$1" == "--uninstall-cleanup" ]] || exit 90\nprintf called >"$TEST_TRACE"\nexit "${TEST_FAIL:-0}"\n',newline='\n');binary.chmod(0o755)
    env=dict(os.environ,TRIM_APPDEST=str(target),TRIM_PKGVAR=str(state),TEST_TRACE=str(trace),TRIM_TEMP_LOGFILE=str(base/'error.txt'))
    env.pop('wizard_keep_data',None)
    def run(**extra):
        return subprocess.run(['bash',str(commands/'uninstall_init')],env=dict(env,**extra),capture_output=True,text=True,timeout=10)
    assert run().returncode==0 and not trace.exists(),'keep must be the default'
    assert run(wizard_keep_data='true').returncode==0 and not trace.exists()
    assert run(wizard_keep_data='false').returncode==0 and trace.exists(),'delete option did not invoke cleaner'
    trace.unlink()
    assert run(wizard_keep_data='false',TEST_FAIL='17').returncode!=0,'cleanup failure hidden'
    trace.unlink()
    assert run(wizard_keep_data='unexpected').returncode!=0 and not trace.exists()
    unrelated=subprocess.Popen(['sleep','60'])
    try:
        (state/'fnsdownload.pid').write_text(str(unrelated.pid))
        assert run(wizard_keep_data='false').returncode!=0,'foreign PID accepted'
        assert unrelated.poll() is None and not trace.exists(),'foreign process stopped or state cleaned'
    finally:
        unrelated.terminate();unrelated.wait(timeout=5)
wizard=json.loads((ROOT/'wizard/uninstall').read_text())
options=wizard[0]['items'][0]['options']
assert {o['value'] for o in options}=={'true','false'}
print('Uninstall keep/delete dispatch, failure reporting, and foreign PID protection passed')

