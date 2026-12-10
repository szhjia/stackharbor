// Compiled only into debug hosts and injected only for an explicitly configured
// isolated native fixture. All operations still traverse the real IPC handler.
(async () => {
  const checks = [];
  const invoke = (command, args = {}) => window.__TAURI_INTERNALS__.invoke(command, args);
  const check = (condition, name) => { if (!condition) throw Error(name); checks.push(name); };
  const rejects = async (command, args) => { try { await invoke(command, args); return false; } catch { return true; } };
  try {
    if (__SMOKE_PHASE__ === 'install') {
      const initial = await invoke('desktop_status');
      check(!initial.complete && !initial.agreement.accepted, 'first-launch-requires-agreement');
      check(await rejects('desktop_set_autostart', {enabled: true}), 'autostart-before-agreement-refused');
      check(await rejects('desktop_uninstall'), 'uninstall-before-agreement-refused');
      const agreement = await invoke('desktop_agreement');
      check(agreement.text.includes('MIT License') && agreement.text.includes('managed PATH') && agreement.publisher.includes('HengKe'), 'full-agreement-publisher-license-preview');
      check(initial.path_targets?.bash.endsWith('/.profile') && initial.path_targets?.zsh.endsWith('/.zprofile'), 'native-preview-skips-dangling-bash-link');
      const options = {acceptAgreement: true, agreementHash: agreement.hash, autoStart: false, migrateConflicts: false, pathTargets: initial.path_targets};
      check(await rejects('desktop_setup', {...options, acceptAgreement: false}), 'declined-agreement-refused');
      const conflict = await invoke('desktop_setup', options);
      check(!conflict.complete && conflict.conflicts.length > 0, 'unowned-cli-preserved-with-conflict');
      const installed = await invoke('desktop_setup', {...options, migrateConflicts: true});
      check(installed.complete && installed.path_blocks_written && installed.background.status === 'enabled' && !installed.autostart.enabled, 'mandatory-install-verified-default-login-off');
      check((await invoke('desktop_setup', options)).complete, 'setup-idempotent-resume');
      check((await invoke('desktop_set_autostart', {enabled: true})).autostart.enabled, 'login-enable-status');
      check(!(await invoke('desktop_set_autostart', {enabled: false})).autostart.enabled, 'login-disable-status');
      const response = await invoke('desktop_request', {method: 'GET', path: '/api/v1/workspaces'});
      check(response.status === 200 && JSON.parse(response.body).data !== undefined, 'real-private-engine-request');
      check(await rejects('desktop_request', {method: 'GET', path: '/engine/v1/shutdown'}), 'lifecycle-route-invoke-refused');
      check(await rejects('desktop_request', {method: 'GET', path: '/api/v1/%2e%2e/secret'}), 'traversal-invoke-refused');
      let first;
      const received = new Promise((resolve, reject) => {
        const timer = setTimeout(() => reject(Error('No native SSE event')), 8000);
        first = window.__TAURI_INTERNALS__.transformCallback(raw => {
          if (raw.message) { clearTimeout(timer); resolve(raw.message); }
        }, false);
      });
      const subscription = await invoke('desktop_subscribe', {path: '/api/v1/events', onEvent: `__CHANNEL__:${first}`});
      const event = await received;
      check(typeof event.event === 'string' && typeof event.data === 'string' && event.event !== 'error', 'real-private-engine-event-channel');
      await invoke('desktop_unsubscribe', {id: subscription});
      window.__TAURI_INTERNALS__.unregisterCallback(first);
      checks.push('native-stream-unsubscribe');
    } else if (__SMOKE_PHASE__ === 'recover') {
      const status = await invoke('desktop_status');
      check(status.complete && status.path_blocks_written && status.conflicts.length === 0 && status.issues.length === 0, 'startup-restores-verified-missing-integrations');
      const checked = await invoke('desktop_status');
      check(checked.complete && !checked.restored_paths?.length, 'recovery-is-idempotent');
    } else if (__SMOKE_PHASE__ === 'restart') {
      const status = await invoke('desktop_status');
      check(status.complete && status.conflicts.length === 0 && status.issues.length === 0, 'restart-verifies-externally-linked-skill');
      const reply = await invoke('desktop_request', {method: 'GET', path: '/api/v1/workspaces'});
      const workspaces = JSON.parse(reply.body).data?.workspaces ?? [];
      const clean = workspaces.find(item => item.root.endsWith('/recovery-clean'));
      const legacy = workspaces.find(item => item.root.endsWith('/recovery-legacy'));
      check(clean?.state === 'offline' && clean.recovery?.state === 'recovered' && !clean.session, 'reboot-recovery-clears-only-verified-workspace');
      check(legacy?.state === 'recovery_required' && legacy.recovery?.findings.some(item => item.code === 'scope_unavailable'), 'legacy-recovery-record-stays-blocked');
      history.pushState(null, '', '/workspaces');
      window.dispatchEvent(new PopStateEvent('popstate'));
      const openButton = root => [...document.querySelectorAll('.workspace-catalogue-item')]
        .find(item => item.querySelector('.workspace-catalogue-path')?.textContent === root)
        ?.querySelector('.desktop-actions button:last-child');
      const deadline = performance.now() + 10000;
      while ((!openButton(clean.root) || !openButton(legacy.root)) && performance.now() < deadline) {
        await new Promise(resolve => setTimeout(resolve, 50));
      }
      check(openButton(clean.root)?.disabled === false && openButton(legacy.root)?.disabled === true, 'real-workspace-ui-reflects-recovery-result');
      document.querySelector('.sidebar-footer a[href="/settings"]').click();
      const settingsDeadline = performance.now() + 10000;
      const integrationPaths = () => [...document.querySelectorAll('.desktop-maintenance .desktop-facts code')].map(code => code.textContent);
      while (!integrationPaths().includes(status.cli_path) && performance.now() < settingsDeadline) {
        await new Promise(resolve => setTimeout(resolve, 50));
      }
      check(integrationPaths().includes(status.cli_path) && integrationPaths().includes(status.skill_path), 'real-settings-show-native-integration-paths');
      check(document.querySelectorAll('.desktop-maintenance .desktop-actions button').length === 4, 'real-settings-show-native-maintenance-controls');
    } else if (__SMOKE_PHASE__ === 'repair-cli') {
      const status = await invoke('desktop_status');
      check(status.can_open && !status.complete && status.cli_update_pending && !status.upgrade_blocked, 'managed-cli-drift-can-be-repaired-with-engine-running');
      check(status.conflicts.length === 0 && status.issues.length === 0, 'verified-cache-link-does-not-ask-for-migration');
      const repaired = await invoke('desktop_setup', {acceptAgreement: true, agreementHash: status.agreement.hash, autoStart: status.autostart.enabled, migrateConflicts: false, pathTargets: null});
      check(repaired.complete && !repaired.cli_update_pending, 'managed-cli-restored-without-migration-checkbox');
      check((await invoke('desktop_setup', {acceptAgreement: true, agreementHash: status.agreement.hash, autoStart: status.autostart.enabled, migrateConflicts: false, pathTargets: null})).complete, 'repeated-cli-repair-is-idempotent');
    } else if (__SMOKE_PHASE__ === 'repair') {
      const status = await invoke('desktop_status');
      check(!status.complete && status.conflicts.length === 1 && status.conflicts[0].path.endsWith('/.claude/skills/stackharbor'), 'changed-link-requires-explicit-migration');
      check(status.can_open, 'installed-console-remains-accessible-with-conflict');
      check(status.path_targets?.bash.endsWith('/.bash_profile') && !status.path_blocks_written, 'new-bash-file-previewed');
      const waitFor = async (query) => {
        const deadline = performance.now() + 10000;
        while (!query() && performance.now() < deadline) {
          await new Promise(resolve => setTimeout(resolve, 50));
        }
        return query();
      };
      const settings = await waitFor(() => document.querySelector('.sidebar-footer a[href="/settings"]'));
      settings?.click();
      const repair = await waitFor(() => document.querySelector('.desktop-maintenance [data-slot="dialog-trigger"]'));
      repair?.click();
      const dialog = await waitFor(() => document.querySelector('.desktop-repair-dialog[role="dialog"]'));
      check(Boolean(dialog?.textContent.includes(status.conflicts[0].path)), 'real-repair-modal-shows-conflict');
      dialog?.querySelector('.desktop-actions button:last-child')?.click();
      check(await waitFor(() => document.querySelector('.desktop-repair-dialog[data-state="open"]') === null), 'real-repair-modal-dismissed');
      const options = {acceptAgreement: true, agreementHash: status.agreement.hash, autoStart: false, migrateConflicts: false, pathTargets: status.path_targets};
      const oldBash = status.path_targets.bash.slice(0, -'.bash_profile'.length) + '.profile';
      const stale = await invoke('desktop_setup', {...options, pathTargets: {...status.path_targets, bash: oldBash}}).catch(error => String(error));
      check(typeof stale === 'string' && stale.includes('Refresh the setup preview'), 'stale-preview-refused');
      const blocked = await invoke('desktop_setup', options);
      check(!blocked.complete && blocked.conflicts.length === 1, 'repair-preserves-user-entry-without-migration');
      const repaired = await invoke('desktop_setup', {...options, migrateConflicts: true});
      check(repaired.complete && repaired.path_blocks_written, 'repair-completes-after-switching-bash-profile');
    } else {
      const removed = await invoke('desktop_uninstall');
      check(!removed.complete && removed.background.status === 'not_registered' && !removed.autostart.enabled, 'idle-uninstall-unregisters-fixture-services');
      check(removed.issues.some(issue => issue.includes('Modified entry preserved')), 'modified-skill-preserved');
    }
    const result = {ok: true, phase: __SMOKE_PHASE__, checks, namespace: window.__STACKHARBOR_DESKTOP__.namespace};
    const deadline = performance.now() + 20000;
    while (!await invoke('desktop_smoke_complete', {token: __SMOKE_TOKEN__, result})) {
      if (performance.now() >= deadline) throw Error('Second workspace window did not open before the deadline');
      await new Promise(resolve => setTimeout(resolve, 50));
    }
  } catch (error) {
    await invoke('desktop_smoke_complete', {token: __SMOKE_TOKEN__, result: {ok: false, phase: __SMOKE_PHASE__, checks, error: String(error)}});
  }
})();
