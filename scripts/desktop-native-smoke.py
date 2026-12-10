#!/usr/bin/env python3
"""Exercise the real macOS WKWebView/native IPC against a private fixture.

Requires a debug .app (release hosts contain no test provider or completion
command). ServiceManagement is replaced only inside the explicitly selected
private debug fixture; no login item, LaunchAgent or real user integration is
registered. The Go engine and all installation files stay under a temporary
0700 HOME, and the signed app bundle is copied without modifying its resources.
"""
import argparse
import hashlib
import json
import os
from pathlib import Path
import secrets
import shutil
import subprocess
import sys
import tempfile
import time


def run(command, **kwargs):
    return subprocess.run(command, check=True, capture_output=True, text=True, timeout=30, **kwargs)


def bash_profile_state(home):
    return run(
        ['/bin/bash', '--login', '-c', '''
printf '%s %s\n' "$STACKHARBOR_ORIGINAL_PROFILE" "${USER_FIXTURE:-untouched}"
case ":$PATH:" in
    *":$HOME/.local/bin:"*) printf '%s' managed ;;
    *) printf '%s' original ;;
esac
'''],
        env={'HOME': str(home), 'PATH': '/usr/bin:/bin'},
    ).stdout


def seed_workspace_recovery(root):
    workspace_entries = {}
    for name in ('recovery-clean', 'recovery-legacy'):
        project = root / name
        project.mkdir(mode=0o700)
        record = {'root': str(project), 'namespace': str(root / 'namespace'), 'state': 'offline'}
        entry = {'record': record, 'mutation': True, 'mutation_action': 'start', 'attempts': {}}
        if name == 'recovery-clean':
            entry['recovery_scope'] = {'boot_id': '00000000-0000-4000-8000-000000000000', 'directories': [str(project)]}
        marker = project / 'unexpected-start'
        (project / 'stackharbor.yaml').write_text('version: 2\nproject: {id: recovery, name: Recovery}\nservices:\n  demo:\n    run: {command: [/usr/bin/touch, ' + json.dumps(str(marker)) + ']}\n')
        key = hashlib.sha256(f'{record["namespace"]}\0{record["root"]}'.encode()).hexdigest()
        workspace_entries[key] = entry
    registry = root / 'engine-state/workspaces.json'
    registry.write_text(json.dumps({'version': 1, 'workspaces': workspace_entries}))
    registry.chmod(0o600)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--app', type=Path, default=Path('desktop/target/debug/bundle/macos/StackHarbor.app'))
    parser.add_argument('--output', type=Path, default=Path('_runtime_verification/desktop/native-smoke.json'))
    args = parser.parse_args()
    if sys.platform != 'darwin':
        parser.error('native smoke requires a macOS GUI session')
    source = args.app.resolve(strict=True)
    executable = source / 'Contents/MacOS/stackharbor-desktop'
    if run([str(executable), '--desktop-smoke-supported']).stdout.strip() != 'true':
        parser.error('build a debug test .app; release hosts cannot enable fixture instrumentation')
    run(['/usr/bin/codesign', '--verify', '--deep', '--strict', str(source)])
    root = Path(tempfile.mkdtemp(prefix='sh-native-', dir='/private/tmp')).resolve()
    root.chmod(0o700)
    engine = None
    application = None
    evidence = {'ok': False, 'app': str(source), 'service_management': 'debug-only isolated provider; real authorization unverified', 'phases': []}
    try:
        home = root / 'home'
        bundle = home / 'Applications/StackHarbor.app'
        shutil.copytree(source, bundle)
        for directory in [home / '.local/bin', home / '.codex', home / '.claude', root / 'runtime', root / 'engine-state', root / 'namespace', root / 'namespace-two']:
            directory.mkdir(parents=True, exist_ok=True, mode=0o700)
            directory.chmod(0o700)
        original_cli = home / '.local/bin/stackharbor'
        original_cli.write_text('fixture user-owned CLI\n')
        bash_profile = home / '.profile'
        original_profile = 'export STACKHARBOR_ORIGINAL_PROFILE=loaded\n'
        user_profile_edit = 'export USER_FIXTURE=preserve\n'
        bash_profile.write_text(original_profile)
        dangling = home / '.bash_login'
        dangling.symlink_to(home / 'missing-profile')
        replacement = home / '.bash_profile'
        replacement_profile = 'export STACKHARBOR_ORIGINAL_PROFILE=switched\nreturn\n'
        install_manifest = home / 'Library/Application Support/com.xahacktech.stackharbor/install.json'
        skill = home / '.agents/skills/stackharbor'
        codex_skill = home / '.codex/skills/stackharbor'
        claude_skill = home / '.claude/skills/stackharbor'
        external_skill = root / 'source-skill'
        assert bash_profile_state(home) == 'loaded untouched\noriginal'
        project = root / 'project'
        project.mkdir(mode=0o700)
        record = project / 'stackharbor.yaml'
        record.write_text('# fixture project must remain unchanged\n')
        seed_workspace_recovery(root)
        env = {**os.environ, 'HOME': str(home), 'STACKHARBOR_NATIVE_SMOKE_DIR': str(root), 'STACKHARBOR_ENGINE_RUNTIME_DIR': str(root / 'runtime'), 'STACKHARBOR_ENGINE_STATE_DIR': str(root / 'engine-state'), 'STACKHARBOR_ENGINE_MODE': 'managed'}
        binary = bundle / 'Contents/MacOS/stackharbor'
        app_binary = bundle / 'Contents/MacOS/stackharbor-desktop'
        with (root / 'engine.log').open('w') as log:
            engine = subprocess.Popen([str(binary), 'engine', 'serve', '--idle-timeout', '300s'], env=env, stdout=log, stderr=subprocess.STDOUT)
        deadline = time.monotonic() + 15
        while True:
            result = subprocess.run([str(binary), 'engine', 'status', '--json'], env=env, capture_output=True, text=True, timeout=5)
            if result.returncode == 0:
                evidence['engine_pid'] = json.loads(result.stdout)['pid']
                break
            if engine.poll() is not None or time.monotonic() > deadline:
                raise AssertionError('isolated engine readiness failed: ' + result.stderr)
            time.sleep(0.05)
        for phase in ['install', 'recover', 'restart', 'repair-cli', 'repair', 'uninstall']:
            config = root / 'smoke.json'
            config.write_text(json.dumps({'token': secrets.token_hex(32), 'phase': phase}))
            config.chmod(0o600)
            output = root / 'result.json'
            output.unlink(missing_ok=True)
            with (root / f'{phase}.log').open('w') as log:
                application = subprocess.Popen([str(app_binary), '--native-smoke', '--namespace', str(root / 'namespace')], env=env, stdout=log, stderr=subprocess.STDOUT)
            forwarded = False
            deadline = time.monotonic() + 60
            while not output.exists():
                if phase == 'install' and not forwarded and (root / 'forward-ready').is_file():
                    forwarding = ['/usr/bin/open', '-n', '-g', '-a', str(bundle)]
                    for name in ['HOME', 'STACKHARBOR_NATIVE_SMOKE_DIR', 'STACKHARBOR_ENGINE_RUNTIME_DIR', 'STACKHARBOR_ENGINE_STATE_DIR', 'STACKHARBOR_ENGINE_MODE']:
                        forwarding += ['--env', f'{name}={env[name]}']
                    forwarding += ['--args', '--native-smoke', '--namespace', str(root / 'namespace-two')]
                    run(forwarding, env=env)
                    forwarded = True
                if application.poll() is not None or time.monotonic() > deadline:
                    raise AssertionError(f'native {phase} did not complete: ' + (root / f'{phase}.log').read_text())
                time.sleep(0.05)
            result = json.loads(output.read_text())
            evidence['phases'].append(result)
            if not result.get('ok'):
                raise AssertionError(f'native {phase} failed: {result}')
            application.wait(timeout=10)
            if application.returncode != 0:
                raise AssertionError(f'native {phase} exited {application.returncode}')
            application = None
            if phase == 'install':
                assert engine.poll() is None, 'quitting native shell stopped the independent engine'
                assert result['namespace'] == str(root / 'namespace'), 'explicit namespace changed'
                assert forwarded, 'fixture did not request the second namespace'
                assert str(root / 'namespace-two') in result['window_namespaces'].values(), 'existing native process did not forward the second namespace'
                assert original_cli.is_symlink(), 'required CLI symlink absent'
                assert (skill / 'SKILL.md').is_file() and (skill / 'references/installation.md').is_file(), 'full skill absent'
                assert codex_skill.readlink() == skill
                assert claude_skill.readlink() == skill
                assert not replacement.exists(), 'install shadowed the original Bash profile'
                assert bash_profile_state(home) == 'loaded untouched\nmanaged'
                manifest_before_recovery = install_manifest.read_bytes()
                cached_cli = original_cli.readlink()
                original_cli.unlink()
                cached_cli.unlink()
                shutil.rmtree(skill)
                claude_skill.unlink()
                (home / '.zprofile').unlink()
            elif phase == 'recover':
                assert install_manifest.read_bytes() == manifest_before_recovery, 'automatic recovery changed recorded ownership'
                assert original_cli.readlink() == cached_cli, 'CLI link was not restored'
                assert cached_cli.parent.name.endswith(hashlib.sha256(cached_cli.read_bytes()).hexdigest()), 'recovered cache differs from recorded digest'
                restored_engine = json.loads(run([str(original_cli), 'engine', 'status', '--json'], env=env).stdout)
                assert restored_engine['pid'] == evidence['engine_pid'], 'recovery restarted the engine'
                assert (skill / 'references/installation.md').is_file(), 'complete skill tree was not restored'
                assert codex_skill.readlink() == skill and claude_skill.readlink() == skill
                assert bash_profile_state(home) == 'loaded untouched\nmanaged'
                for shell in ['.zprofile', bash_profile.name]:
                    profile = home / shell
                    assert profile.read_text().count('# >>> StackHarbor managed PATH >>>') == 1
                    with profile.open('a') as stream:
                        stream.write(user_profile_edit)
                # Move Bash startup to a different profile and remove the old managed block.
                bash_profile.write_text(original_profile + user_profile_edit)
                replacement.write_text(replacement_profile)
                manifest_before_restart = install_manifest.read_bytes()
                skill.rename(external_skill)
                skill.symlink_to(external_skill)
                for alias in [codex_skill, claude_skill]:
                    alias.unlink()
                    alias.symlink_to(external_skill)
            elif phase == 'restart':
                assert install_manifest.read_bytes() == manifest_before_restart, 'checking status changed recorded ownership'
                alternate_cli = root / 'alternate-cli'
                shutil.copy2(cached_cli, alternate_cli)
                run(['/usr/bin/codesign', '--force', '--sign', '-', '--identifier', 'stackharbor.fixture.alternate', str(alternate_cli)])
                alternate_digest = hashlib.sha256(alternate_cli.read_bytes()).hexdigest()
                displaced_cli = cached_cli.parent.parent / f'0.0.0-{alternate_digest}' / 'stackharbor'
                displaced_cli.parent.mkdir(mode=0o700)
                alternate_cli.rename(displaced_cli)
                original_cli.unlink()
                original_cli.symlink_to(displaced_cli)
            elif phase == 'repair-cli':
                manifest = json.loads(install_manifest.read_text())
                assert original_cli.readlink() == cached_cli, 'managed CLI drift was not repaired'
                assert Path(manifest['artifacts']['cli']['backup']).readlink() == displaced_cli, 'replaced link was not backed up'
                assert engine.poll() is None, 'link-only repair stopped the engine'
                claude_skill.unlink()
                claude_skill.write_text('fixture user-owned skill entry\n')
            elif phase == 'repair':
                manifest = json.loads(install_manifest.read_text())
                assert '.profile' not in manifest['artifacts'], 'obsolete Bash integration is still tracked'
                assert bash_profile.read_text() == original_profile + user_profile_edit
                assert replacement.read_text().count('# >>> StackHarbor managed PATH >>>') == 1
                assert bash_profile_state(home) == 'switched untouched\noriginal', 'repair changed Bash startup behavior'
                assert skill.readlink() == external_skill and codex_skill.readlink() == external_skill, 'repair replaced a verified external link'
                assert claude_skill.readlink() == skill, 'explicit repair did not restore the compatibility link'
                for artifact in manifest['artifacts'].values():
                    artifact.pop('path_file_created', None)
                    artifact.pop('path_separator_added', None)
                install_manifest.write_text(json.dumps(manifest))
                with (skill / 'SKILL.md').open('a') as stream:
                    stream.write('\nfixture-user-edit-preserve\n')
        assert not original_cli.exists() and not original_cli.is_symlink(), 'owned CLI was not removed'
        assert skill.readlink() == external_skill and codex_skill.readlink() == external_skill, 'uninstall removed external links'
        assert not claude_skill.exists() and not claude_skill.is_symlink(), 'uninstall kept the repaired owned link'
        assert (external_skill / 'SKILL.md').read_text().endswith('fixture-user-edit-preserve\n'), 'modified skill was removed'
        assert (home / '.zprofile').read_text() == user_profile_edit, 'shell uninstall removed user edits'
        assert dangling.is_symlink() and not dangling.exists(), 'dangling Bash profile was changed'
        assert replacement.read_text() == replacement_profile
        assert bash_profile.read_text() == original_profile + user_profile_edit
        assert bash_profile_state(home) == 'switched untouched\noriginal'
        backups = home / 'Library/Application Support/com.xahacktech.stackharbor/backups'
        regular_backups = [path for path in backups.iterdir() if not path.is_symlink() and path.is_file()]
        assert any(path.read_bytes() == b'fixture user-owned CLI\n' for path in regular_backups), 'migration backup was lost'
        assert any(path.read_bytes() == b'fixture user-owned skill entry\n' for path in regular_backups), 'skill conflict backup was lost'
        assert record.read_text() == '# fixture project must remain unchanged\n', 'project files were changed'
        assert not list(root.glob('recovery-*/unexpected-start')), 'startup recovery launched a project command'
        engine.wait(timeout=10)
        assert engine.returncode == 0, 'idle uninstall did not stop the fixture engine cleanly'
        evidence['ok'] = True
        evidence['checks'] = ['signed-bundle-resources', 'real-wkwebview-native-invoke', 'real-private-engine-http-sse', 'per-window-namespace', 'launchservices-new-instance-forwarding', 'shell-exit-preserves-engine', 'resumable-required-install', 'automatic-missing-integration-recovery', 'externally-linked-skill-after-restart', 'backed-up-conflict-repair', 'unchanged-owned-uninstall', 'modified-user-data-preserved', 'bash-login-profile-preserved', 'early-return-keeps-login-path-unchanged', 'legacy-manifest-uninstall']
    except Exception as error:
        evidence['error'] = str(error)
        evidence['fixture'] = str(root)
        raise
    finally:
        if application is not None and application.poll() is None:
            application.terminate()
            application.wait(timeout=10)
        if engine is not None and engine.poll() is None:
            # This process was created by this fixture and never starts services.
            engine.terminate()
            engine.wait(timeout=10)
        args.output.parent.mkdir(parents=True, exist_ok=True)
        args.output.write_text(json.dumps(evidence, indent=2) + '\n')
        if evidence['ok']:
            shutil.rmtree(root)
        print(json.dumps(evidence, indent=2))


if __name__ == '__main__':
    main()
