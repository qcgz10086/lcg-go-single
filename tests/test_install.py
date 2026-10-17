#!/usr/bin/env python3
"""Run the real installer in a private fake root; never operate on host services/network."""
import hashlib
import json
import os
import pathlib
import shutil
import subprocess
import tempfile
import unittest

PROJECT = pathlib.Path(__file__).resolve().parents[1]
FAKE = r'''#!/usr/bin/env python3
import os,sys,json,pathlib
p=pathlib.Path(os.environ['LCG_FAKE_STATE']);s=json.loads(p.read_text())
name=pathlib.Path(sys.argv[0]).name;a=sys.argv[1:]
s.setdefault('log',[]).append([name,*a])
def done(code=0,text=''):
 p.write_text(json.dumps(s));print(text);sys.exit(code)
def fail(stage,text):
 s.setdefault('failure_checkpoints',[]).append({'stage':stage,'log_index':len(s['log'])-1})
 done(1,text)
if name=='id':done(0,str(s.get('fake_uid',0)))
if name in ('apk','apt-get','curl'):
 s.setdefault('package_states',[]).append({'command':[name,*a],'active':list(s['active']),'recovered':s.get('recovered',False)})
 if s.get('require_native_packages') and ('lcg-go' in s['active'] or not s.get('recovered')):
  fail('package-order','dependency command reached active or unrecovered proxy')
 stage='curl' if name=='curl' else 'apk-install' if name=='apk' else 'apt-'+a[0]
 if s.get('fail_stage')==stage:fail(stage,'simulated '+stage+' failure')
 if name=='curl':
  pathlib.Path(a[a.index('-o')+1]).write_text('fake signing key; no network request')
 elif (name=='apk' and a[0]=='add') or (name=='apt-get' and a[0]=='install' and 'sing-box' in a):
  sb=pathlib.Path(os.environ['LCG_FAKE_BIN'])/'sing-box';sb.write_text(pathlib.Path(sys.argv[0]).read_text());sb.chmod(0o755)
 done()
if name=='sing-box':done(0,'sing-box version 1.12.12\nTags: with_clash_api')
if name=='supervise-daemon':done()
if name=='systemctl':
 op=a[0]
 if op in ('is-active','is-enabled'):
  key='active' if op=='is-active' else 'enabled';done(0 if a[-1] in s[key] else 3)
 if op=='daemon-reload':done()
 if op in ('start','stop','restart'):
  n=a[1]
  if n=='lcg-go-watchdog.service' and op in ('start','restart') and s.get('fail_stage')=='watchdog':
   s['fail_stage']=None;fail('watchdog','simulated new watchdog start failure')
  if op=='stop':s['active']=[x for x in s['active'] if x!=n]
  elif n not in s['active']:s['active'].append(n)
  done()
 if op in ('enable','disable'):
  n=a[-1];key='enabled'
  if op=='disable':s[key]=[x for x in s[key] if x!=n]
  elif n not in s[key]:s[key].append(n)
  if '--now' in a:
   if op=='disable':s['active']=[x for x in s['active'] if x!=n]
   elif n not in s['active']:s['active'].append(n)
  done()
if name=='rc-service':
 n,op=a[:2]
 if op=='status':done(0 if n in s['active'] else 3,'started' if n in s['active'] else 'stopped')
 if n=='lcg-go-watchdog' and op in ('start','restart') and s.get('fail_stage')=='watchdog':
  s['fail_stage']=None;fail('watchdog','simulated new watchdog start failure')
 if op=='stop':s['active']=[x for x in s['active'] if x!=n]
 elif n not in s['active']:s['active'].append(n)
 done()
if name=='rc-update':
 if a[0]=='show':done(0,'\n'.join(x+' | default' for x in s['enabled']))
 n=a[1]
 if a[0]=='del':s['enabled']=[x for x in s['enabled'] if x!=n]
 elif n not in s['enabled']:s['enabled'].append(n)
 done()
# Only the manager boundary is stubbed. The real install.sh orchestrates every call.
if a:
 if a[0]=='recover':
  root=pathlib.Path(os.environ['LCG_FAKE_ROOT'])
  if not (root/'etc/systemd/system/lcg-go.service').exists() and not (root/'etc/init.d/lcg-go').exists():done(1,'service does not exist')
  s['active']=[x for x in s['active'] if x!='lcg-go']
  s['enabled']=[x for x in s['enabled'] if x!='lcg-go']
  s['recovered']=True
 if a[0]=='doctor' and s.get('fail_stage')=='doctor':fail('doctor','simulated capability failure')
 if a[0] in ('enable','upgrade-enable'):
  s['boot_at_activation']='lcg-go' in s['enabled']
  if 'lcg-go' not in s['active']:s['active'].append('lcg-go')
  s['pending_boot']=(a[1]=='yes') if a[0]=='upgrade-enable' else True
 if a[0]=='confirm':
  if s.pop('pending_boot',True):
   if 'lcg-go' not in s['enabled']:s['enabled'].append('lcg-go')
  else:s['enabled']=[x for x in s['enabled'] if x!='lcg-go']
 done()
done()
'''


class InstallerTests(unittest.TestCase):
    def run_case(self, osname, upgrade=False, active=False, enabled=False,
                 fail=False, watch=False, legacy=False, fail_stage='doctor',
                 confirm_after=False, missing_backend=False, native_packages=False,
                 fake_uid=0):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        base = pathlib.Path(temp.name)
        root, pkg, binpath = (base / name for name in ('root', 'package', 'bin'))
        for directory in (root, pkg, binpath):
            directory.mkdir()
        # Hermetic PATH prevents accidental host package/network/service calls and
        # makes the absent-backend scenario independent of host installations.
        for name in ('sh', 'python3', 'uname', 'dirname', 'sha256sum', 'chmod', 'install',
                     'date', 'mkdir', 'cp', 'rm', 'mv', 'awk', 'cat'):
            (binpath / name).symlink_to(shutil.which(name))
        names = ['id', 'apk', 'apt-get', 'curl', 'systemctl', 'rc-service',
                 'rc-update', 'supervise-daemon']
        if not missing_backend:
            names.append('sing-box')
        for name in names:
            path = binpath / name
            path.write_text(FAKE)
            path.chmod(0o755)
        (pkg / 'dist').mkdir()
        for arch in ('amd64', 'arm64'):
            path = pkg / 'dist' / ('lcg-linux-' + arch)
            path.write_text(FAKE)
            path.chmod(0o755)
        (pkg / 'SHA256SUMS').write_text(''.join(
            hashlib.sha256(path.read_bytes()).hexdigest() + '  ' +
            str(path.relative_to(pkg)) + '\n' for path in (pkg / 'dist').iterdir()))
        for directory in ('etc/lcg-go', 'etc/systemd/system', 'etc/init.d',
                          'etc/apt/sources.list.d', 'usr/local/bin', 'var/backups', 'dev/net'):
            (root / directory).mkdir(parents=True, exist_ok=True)
        (root / 'etc/os-release').write_text('ID=' + osname + '\n')
        if osname == 'alpine':
            (root / 'etc/alpine-release').write_text('3.test')
        wd = 'lcg-go-watchdog' + ('.service' if osname == 'debian' else '')
        units = 'etc/systemd/system' if osname == 'debian' else 'etc/init.d'
        marker = b'original-state-bytes'
        old_files = {}
        if upgrade:
            path = root / 'usr/local/bin/lcg'
            path.write_text(FAKE.replace('#!/usr/bin/env python3\n', '#!/usr/bin/env python3\n# original manager bytes\n', 1))
            path.chmod(0o755)
            (root / 'etc/lcg-go/state.json').write_bytes(marker)
            for name in ('lcg-go', 'lcg-go-bot', wd):
                suffix = '.service' if osname == 'debian' and not name.endswith('.service') else ''
                (root / units / (name + suffix)).write_text('old-definition')
        if legacy:
            (root / 'etc/systemd/system/lcg-go-rollback.timer').write_text('old-timer')
            (root / 'etc/systemd/system/lcg-go-rollback.service').write_text('old-timer-service')
        old_files = {path: path.read_bytes() for path in root.rglob('*') if path.is_file()}
        state = base / 'state.json'
        state.write_text(json.dumps({
            'active': (['lcg-go'] if active else []) + ([wd] if watch else []) +
                      (['lcg-go-rollback.timer'] if legacy else []),
            'enabled': (['lcg-go'] if enabled else []) + ([wd] if watch else []) +
                       (['lcg-go-rollback.timer'] if legacy else []),
            'fail_stage': fail_stage if fail else None, 'fake_uid': fake_uid,
            'require_native_packages': native_packages,
        }))
        script = (PROJECT / 'install.sh').read_text()
        for prefix in ('/usr/local/', '/etc/', '/var/backups/', '/dev/net/'):
            script = script.replace(prefix, str(root) + prefix)
        script = script.replace('[ -c ' + str(root) + '/dev/net/tun ]',
                                '[ -d ' + str(root) + '/dev/net ]')
        path = pkg / 'install.sh'
        path.write_text(script)
        env = dict(os.environ, PATH=str(binpath),
                   LCG_FAKE_STATE=str(state), LCG_FAKE_ROOT=str(root), LCG_FAKE_BIN=str(binpath))
        proc = subprocess.run(['sh', str(path)], env=env, text=True, capture_output=True)
        actual = json.loads(state.read_text())
        if fail:
            self.assertNotEqual(proc.returncode, 0, proc.stdout + proc.stderr)
            checkpoints = actual.get('failure_checkpoints', [])
            self.assertTrue(any(item['stage'] == fail_stage for item in checkpoints),
                            'installer did not reach injected failure checkpoint ' + fail_stage + ': ' +
                            proc.stdout + proc.stderr + '\n' + json.dumps(actual))
            self.assertIn('安装失败，恢复旧管理程序/配置/服务', proc.stderr,
                          'rollback_install did not run: ' + proc.stdout + proc.stderr)
            if upgrade:
                # A recover after the injected failure proves the rollback body was reached.
                index = next(item['log_index'] for item in checkpoints if item['stage'] == fail_stage)
                self.assertTrue(any(command[1:] == ['recover']
                                    for command in actual['log'][index + 1:]), actual['log'])
                for path, content in old_files.items():
                    self.assertEqual(path.read_bytes(), content, str(path))
            self.assertEqual('lcg-go' in actual['active'], active)
            self.assertEqual('lcg-go' in actual['enabled'], enabled)
            self.assertEqual(wd in actual['active'], watch)
            self.assertEqual(wd in actual['enabled'], watch)
        else:
            self.assertEqual(proc.returncode, 0, proc.stdout + proc.stderr)
            self.assertEqual('lcg-go' in actual['active'], active)
            self.assertEqual('lcg-go' in actual['enabled'], enabled and not active)
            self.assertIn(wd, actual['active'])
            self.assertIn(wd, actual['enabled'])
            self.assertIn('LCG Go v1.1.0-rc7 安装完成', proc.stdout)
            if upgrade:
                self.assertEqual((root / 'etc/lcg-go/state.json').read_bytes(), marker)
            if active:
                self.assertFalse(actual['boot_at_activation'], 'startup enabled before upgrade-enable')
                self.assertEqual(actual['pending_boot'], enabled)
                enable_command = ['systemctl', 'enable', 'lcg-go'] if osname == 'debian' else ['rc-update', 'add', 'lcg-go', 'default']
                self.assertNotIn(enable_command, actual['log'], 'startup enabled during pending confirmation')
                self.assertIn('180秒', proc.stdout)
        self.assertIn(['id', '-u'], actual['log'])
        if native_packages:
            stop_command = ['systemctl', 'stop', 'lcg-go'] if osname == 'debian' else ['rc-service', 'lcg-go', 'stop']
            self.assertIn(stop_command, actual['log'])
            package_states = actual.get('package_states', [])
            self.assertTrue(package_states, actual)
            for snapshot in package_states:
                self.assertNotIn('lcg-go', snapshot['active'], snapshot)
                self.assertTrue(snapshot['recovered'], snapshot)
        if missing_backend and not fail:
            self.assertTrue((binpath / 'sing-box').exists())
            if osname == 'debian':
                self.assertIn(['apt-get', 'install', '-y', 'sing-box'], actual['log'])
                self.assertEqual((root / 'etc/apt/keyrings/sagernet.asc').read_text(),
                                 'fake signing key; no network request')
                self.assertIn('https://deb.sagernet.org/',
                              (root / 'etc/apt/sources.list.d/sagernet.sources').read_text())
        if legacy:
            self.assertEqual('lcg-go-rollback.timer' in actual['active'], fail)
            self.assertEqual('lcg-go-rollback.timer' in actual['enabled'], fail)
            self.assertEqual((root / 'etc/systemd/system/lcg-go-rollback.timer').exists(), fail)
        if confirm_after:
            self.assertIn(['lcg', 'upgrade-enable', 'yes' if enabled else 'no'], actual['log'])
            confirmation = subprocess.run([str(root / 'usr/local/bin/lcg'), 'confirm'],
                                          env=env, text=True, capture_output=True)
            self.assertEqual(confirmation.returncode, 0, confirmation.stdout + confirmation.stderr)
            actual = json.loads(state.read_text())
            self.assertIn('lcg-go', actual['active'])
            self.assertEqual('lcg-go' in actual['enabled'], enabled)
        return root

    def test_first_install_stays_disabled(self):
        for osname in ('debian', 'alpine'):
            with self.subTest(osname=osname):
                self.run_case(osname)

    def test_upgrade_preserves_enabled_and_active_flags(self):
        for osname in ('debian', 'alpine'):
            for active, enabled in ((False, False), (False, True), (True, False), (True, True)):
                with self.subTest(osname=osname, active=active, enabled=enabled):
                    self.run_case(osname, True, active, enabled)

    def test_failed_upgrade_restores_old_files_and_watchdog(self):
        for osname in ('debian', 'alpine'):
            with self.subTest(osname=osname):
                self.run_case(osname, True, False, True, True, True)

    def test_failed_active_upgrade_restores_running_service(self):
        for osname in ('debian', 'alpine'):
            with self.subTest(osname=osname):
                self.run_case(osname, True, True, True, True)

    def test_rc1_timer_migration_and_failed_upgrade_restore(self):
        for fail in (False, True):
            with self.subTest(fail=fail):
                self.run_case('debian', True, False, True, fail, False, True)

    def test_failed_new_watchdog_start_restores_migrated_timer(self):
        self.run_case('debian', True, False, True, True, False, True, 'watchdog')

    def test_failed_new_watchdog_start_restores_both_platforms(self):
        for osname in ('debian', 'alpine'):
            with self.subTest(osname=osname):
                self.run_case(osname, True, True, True, True, True, fail_stage='watchdog')

    def test_active_upgrade_confirmation_preserves_startup_policy(self):
        for osname in ('debian', 'alpine'):
            for enabled in (False, True):
                with self.subTest(osname=osname, enabled=enabled):
                    self.run_case(osname, True, True, enabled, confirm_after=True)

    def test_preflight_root_failure_cannot_pass_as_rollback(self):
        for stage in ('doctor', 'watchdog', 'apt-update'):
            with self.subTest(stage=stage):
                with self.assertRaisesRegex(AssertionError, 'did not reach injected failure checkpoint ' + stage) as rejected:
                    self.run_case('debian', True, True, True, True, fail_stage=stage, fake_uid=1235)
                self.assertIn('请以 root 运行 install.sh', str(rejected.exception))
                self.assertNotIn('安装失败，恢复旧管理程序/配置/服务', str(rejected.exception))
                self.assertIn('"log": [["id", "-u"]]', str(rejected.exception))

    def test_active_proxy_is_stopped_and_recovered_before_packages(self):
        for osname in ('debian', 'alpine'):
            with self.subTest(osname=osname):
                self.run_case(osname, True, True, True, native_packages=True)

    def test_dependency_failure_rolls_back_active_upgrade(self):
        for osname, stages in (('debian', ('apt-update', 'apt-install', 'curl')),
                               ('alpine', ('apk-install',))):
            for stage in stages:
                with self.subTest(osname=osname, stage=stage):
                    self.run_case(osname, True, True, True, True, True,
                                  fail_stage=stage, missing_backend=stage == 'curl', native_packages=True)

    def test_first_install_can_bootstrap_missing_backend(self):
        for osname in ('debian', 'alpine'):
            with self.subTest(osname=osname):
                self.run_case(osname, missing_backend=True)

    def test_first_install_dependency_failure_rolls_back_without_services(self):
        for osname, stage in (('debian', 'apt-update'), ('alpine', 'apk-install')):
            with self.subTest(osname=osname):
                root = self.run_case(osname, fail=True, fail_stage=stage, missing_backend=True)
                self.assertFalse((root / 'usr/local/bin/lcg').exists())
                self.assertFalse((root / 'etc/systemd/system/lcg-go.service').exists())
                self.assertFalse((root / 'etc/init.d/lcg-go').exists())


if __name__ == '__main__':
    unittest.main()
