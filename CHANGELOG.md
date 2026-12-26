# Changelog

Notable user-facing changes are recorded here, newest first. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and version numbers follow
[Semantic Versioning](https://semver.org/spec/v2.0.0.html). StackHarbor remains in the 0.x development phase. YAML protocol versions remain independent of executable release versions.

## [Unreleased]

## [0.10.6] - 2026-12-26

### Changed

- Rebuild the macOS desktop app and Linux CLI packages from the 0.10.5
  codebase. The scheduling and startup fixes from 0.10.5 are unchanged.

### Upgrade notes

- Upgrading from 0.10.5 is optional. No project configuration changes are
  required. On macOS, let active work finish before switching the CLI and
  engine in Settings.

## [0.10.5] - 2026-12-26

### Fixed

- Give macOS engine-managed services and tasks application scheduling policy
  so cold builds can reach readiness without inheriting the background
  engine's resource limits. The engine itself stays in the background.
- Confirm that the target program started before reporting a successful
  launch on macOS. Discard expired launch requests even when the engine
  temporarily stops responding.

### Security

- Update the frontend test dependency parse5 from 8.0.1 to 8.1.1.

### Upgrade notes

- No project configuration changes are required. On macOS, let active work
  finish and stop running projects before switching the CLI and engine to
  the new version in Settings. Existing sessions keep using the old engine.

## [0.10.4] - 2026-12-21

### Fixed

- Wait briefly for workspace recovery when opening the console after a reboot.
  Retry an incomplete scan and show the reason for a blocked check, including
  relevant process IDs and ports.
- Recognize the CLI's own `--root` argument. When all services and tasks run in
  subdirectories, a terminal at the workspace root alone no longer blocks recovery.

### Security

- Update the Vite development and build dependency from 8.3.5 to 8.3.8.

### Upgrade notes

- Earlier sessions lack the new launch directory information and may still
  require review in Workspaces. Recovery never replays project starts.

## [0.10.3] - 2026-12-14

### Fixed

- Start independent projects from the same terminal while another service is
  waiting for readiness. Stop a starting project with `x` without disturbing
  other projects or losing a pending confirmation.
- Share prerequisite launches across overlapping starts and reject duplicate
  starts of the same target. Reserve declared ports before launching children
  to prevent competing workspaces from claiming the same port.
- Drain outstanding operations before closing a session.

## [0.10.2] - 2026-12-14

### Fixed

- Keep macOS engine and session control files in Application Support so clearing
  user caches no longer disconnects running workspaces. Preserve workspace
  profiles and pending recovery checks across the move.
- Wait for a closing session to finish before reopening it. Explain how to
  reload changed configuration when terminals share a workspace session.
- Show Unknown when the terminal loses its session snapshot. Base project
  status on default services when present and flag partially running projects.

### Upgrade notes

- Use the previous CLI to close active workspaces and stop the old engine before
  upgrading. If its control files are missing, check the running services before
  scheduling maintenance. Old logs and operation receipts stay in the old directory.

## [0.10.1] - 2026-12-10

### Fixed

- Keep desktop settings available when a CLI update is waiting for active
  workspaces to stop. Review and retry installation repairs in a dialog.
- Automatically back up and repair a previously managed CLI link that points
  to another verified StackHarbor cache entry. External files still require
  explicit approval before migration.
- Disable edge rubber banding in the macOS desktop WebView.
- Preserve workspace registration order in the CLI and isolate port checks
  before starting services from dashboard scans.
- Show a success notification after an application operation completes.

### Upgrade notes

- Stop active workspaces through StackHarbor before switching the macOS engine.
  Open **Settings → Repair integrations** to install the matching CLI.

## [0.10.0] - 2026-11-29

### Added

- Open the console on an Applications list with workspace and state filters,
  per-service controls, and a dedicated logs page. Return from logs to the same
  filtered list and page.
- Recheck workspaces after an unclean engine exit. A successful check after a
  verified reboot enables reopening without replaying service starts. Workspaces
  that need manual review show the reason and offer another check.

### Changed

- Refresh the console shell, breadcrumbs and table layout. The shared tables
  have sticky headers, their own scrolling region and pagination.
- Start desktop agreement, required CLI/skill and PATH choices selected while
  keeping them editable until Install. Show the complete installation agreement
  through an inline dialog link in the system-preferred or selected language.
  Keep login startup unchanged and conflicting-file migration explicitly opt-in.

### Fixed

- Restore missing desktop integrations when their recorded contents can be
  verified. Preserve modified files for explicit repair and validate the login
  shell profile before applying PATH changes.
- Handle stale macOS background service registration after an upgrade and
  preserve Docker resource identity when another client changes the workspace.

### Upgrade notes

- Use the existing workspace controls to stop running workspaces before
  upgrading the macOS app. Complete desktop setup to install the matching CLI
  and skill, then reopen the workspaces you need.

## [0.9.3] - 2026-11-19

### Added

- Start the current workspace in the background with `stackharbor -d` or
  `--daemon`. Use `--yes` in scripts or `--dry-run --json` to preview the
  declared startup scope and dependencies.
- Manage macOS workspaces with a shared per-user background engine. Services
  and accepted operations continue when terminal or desktop clients detach.

### Changed

- The macOS app installs the matching CLI and StackHarbor skill and registers
  a user LaunchAgent for the background engine.
- Public distribution includes signed and notarized DMGs for Apple Silicon and
  Intel Macs, plus CLI archives for Linux arm64 and amd64.

### Upgrade notes

- Stop running workspaces through their StackHarbor controls before upgrading
  the macOS app. After setup, reopen and start the workspaces you need.

## [0.9.2] - 2026-11-03

### Changed

- Simplify CLI action confirmations to a single list with the operation count,
  application/service names, paths and declared ports. Remove the duplicate
  Selected scope and Plan scope lists; display the retained execution plan once.
- Cycle application paths through four readable colors in light and dark
  terminals. Keep services from the same application in the same color, wrap
  long paths and paginate confirmation details on smaller terminals.

### Fixed

- Preserve application names when service names default to `web` or `dev`, and
  keep configured service names visible alongside their application names.
- Bound confirmation paging so PageUp moves immediately after reaching the
  final page. Preserve conflicting-process details before authorizing release.

### Upgrade notes

- Existing project registrations and session protocol 1 remain supported.
  Restart StackHarbor to load the updated confirmation screen.
- CLI and desktop versions must match. Desktop builds remain internal test
  builds; the public CLI archives are independent of desktop installation.

## [0.9.1] - 2026-11-03

### Fixed

- Reset accepted desktop control sockets to blocking mode on macOS while
  retaining bounded read/write timeouts. Darwin inherits the listener's
  nonblocking flag; reading before a client sends its request previously closed
  the connection early and intermittently made `stackharbor desktop` fail with
  `broken pipe`. Add unit and native delayed-client regression coverage.
- Publish the configured desktop control socket atomically, so concurrent cold
  launches cannot observe the temporary permissions between bind and chmod.
  Publication refuses to overwrite an endpoint created concurrently.

### Upgrade notes

- Upgrade CLI and desktop together to 0.9.1. Existing project registrations and
  session protocol 1 remain supported. Desktop installers remain internal,
  ad-hoc-signed test builds unless signing and notarization are configured.

## [0.9.0] - 2026-11-03

### Added

- Optional macOS/Linux desktop master embeds the existing Web console, discovers
  terminal-owned sessions, and supports separate discovery namespaces. Closing a
  window hides it; quitting the master stops only its own gateways.
- Matching desktop sidecar, CLI launcher, installer builds and native lifecycle
  verification scripts. `run --no-desktop` keeps terminal-only operation.

### Fixed

- Refuse to start services when process-tree inspection is unavailable, before
  executing their commands. During shutdown, refresh known process identities even
  if discovery fails, and report unknown descendant cleanup without falsely
  retaining exited processes or claiming complete cleanup.
- Print captured terminal output when PTY integration tests fail, including
  permission errors that previously appeared only as an unexplained exit code.
- Keep Linux process birth identities stable across wall-clock corrections using
  kernel start ticks and a private boot-bound epoch.

### Upgrade notes

- CLI and desktop versions must match. Existing project registrations and session
  protocol 1 remain supported; restart StackHarbor processes to load the new code.
- macOS desktop test installers are ad-hoc signed and not notarized. Public
  desktop distribution requires signing and notarization credentials; CLI archives
  remain independent of desktop installation. Windows is unsupported.
- Process-tree inspection requires `ps` and permission to inspect processes. A
  restricted agent sandbox may need an approved execution environment.
- The bundled skill remains at version 0.4.1.

## [0.8.0] - 2026-11-02

### Added

- Reopening an occupied workspace displays its owner and close plan, with one
  confirmation to close it and reopen in the current terminal, or options to
  locate the existing window and cancel. Configuration is reloaded before the
  new console opens; other workspaces and persistent resources are preserved.

### Changed

- CLI `start`/`restart` now match the TUI's combined port-release and launch
  plans. Conflicting declared ports show PID and command; one confirmation (or
  noninteractive `--yes`) approves both effects. JSON plans/operations use
  `release-start`/`release-restart`. `--dry-run` remains read-only.

### Fixed

- Legacy session shutdown rechecks the selected session identity after
  confirmation so a replacement owner cannot inherit approval.
- Terminal input shutdown on macOS/BSD and Linux waits for an active read to
  finish before closing its descriptors, preventing a data race during
  cancellation and exit.

### Upgrade notes

- Existing YAML registrations and session protocol 1 remain supported. Replace
  the binary and restart StackHarbor processes to load this version.
- The bundled skill remains at version 0.4.1.

## [0.7.0] - 2026-10-28

### Added

- Adopt existing Docker containers as registered v2 resources with explicit
  managed or observe-only control, availability checks and resource dependencies.
  Opt managed resources into global actions with `all_actions`.
- Console search, sorting, selection visibility, log stream filters and copying,
  plus operation tracking that survives reloads and session discovery loss.
- Verified foreground development reload guidance, a fallback watcher, and
  integration coverage for native Vite HMR and adopted-container lifecycle.

### Changed

- Refined the runtime workbench, workspace/resource tables, responsive navigation
  and shared typography for clearer ownership, readiness and abnormal-node counts.
- Compose project names accept valid leading digits; inactive profiles no longer
  alter default resource registration.

### Fixed

- Global actions respect explicit participation and observe-only resources,
  preserve dependency ordering, and recover dependent services after restart.
- Workbench attention and workspace abnormal counts include failed readiness,
  unavailable resources and unresolved identities without misreporting healthy
  externally observed listeners as port conflicts.
- stdout/stderr log filters include all task phases and copy exactly the visible
  output while retaining phase labels.
- Console operation and log views recover retained results after reconnects
  without automatically repeating uncertain action submissions.

### Security

- Removed the vulnerable shadcn CLI dependency chain and unused chart packages.

### Upgrade notes

- Existing YAML registrations and session protocol 1 remain supported. Replace
  the binary and restart StackHarbor processes to load this version.
- Existing-container resources require explicit project/service labels and
  persistent lifetime. StackHarbor does not rebuild their images, remove them,
  or add source watching; use the application's foreground development command
  for hot reload. The bundled skill is version 0.4.1.

## [0.6.1] - 2026-10-07

### Fixed

- `plan` and `task run` accept global options before positional subcommands.
- Environment file loading stops after the configured 1 MiB limit instead of
  reading an entire oversized file into memory.
- Session logs and history redact short secrets, API keys, overlapping secret
  values, and passwords printed separately from their connection URLs.

### Added

- Repository-local Go development skills for layout, CLI, testing, concurrency,
  and security reviews.

### Upgrade notes

- Existing registrations and session protocols remain compatible. Restart
  running StackHarbor processes to use the updated binary.

## [0.6.0] - 2026-10-07

### Added

- Console settings for English or Chinese, three text sizes (12px, 13px and
  14px), and light, dark or system-following appearance. Browser preferences
  persist across reloads; compact 12px text is the default.
- `make clean` for generated root `dist/` output.

### Changed

- Consolidated everyday console typography into three sizes and tightened
  navigation, table rows and page spacing to show more data.
- Successful builds keep only the newest rollback binary in `dist/`.
  Successful releases remove archives from other versions after packaging.

### Upgrade notes

- Existing registrations and session protocols remain compatible. Replace and
  restart the installed binary to use the new console; preferences are stored
  locally in each browser. The bundled skill remains at version 0.4.0.

## [0.5.0] - 2026-10-07

### Added

- Bookmarkable console routes for Overview, Workspaces, Resources, Operations
  and workspace tabs, with browser Back/Forward and persistent log targets.
- Shared design tokens and reusable cards, metric lists, entity details,
  responsive tables and console layout, with design-system maintenance guidance.
- StackHarbor brand assets and favicon in the embedded browser console.

### Changed

- Local browsers open the ordinary gateway URL without a one-use launch link.
  Request-protection sessions and CSRF tokens are established and renewed
  automatically; uncertain operation submissions are never automatically retried.
- Workspace and resource tables use compact rows with expandable ownership and
  shared detail popovers. Node actions use menus and retain plan confirmation.

### Fixed

- Closing a node action review restores focus to its initiating action button,
  including when the action menu closes while the review opens.

### Upgrade notes

- Exact Host/Origin checks, cross-site Fetch Metadata rejection and CSRF checks
  remain enforced. The local control gateway is accessible to other local users
  and programs; it does not provide an OS-user authentication boundary.
- Existing YAML registrations and session protocols remain supported. Replace
  the binary to use the new console; running processes retain their loaded
  version until restarted. The bundled skill remains at version 0.4.0.

## [0.4.0] - 2026-10-06

### Added

- Ordered Compose `files`, `project_directory`, and `env_files` for v2 resources,
  with backward-compatible single `file` input and a runnable two-file example.
- Official Compose model validation shared with runtime scope, physical resource
  locking, and configuration drift checks before container actions.

### Changed

- v2 Compose validation now requires the Docker CLI and Compose plugin, even for
  single-file resources; parsing does not require a running engine.
- Compose input or resolved-model changes require reopening the workspace and
  requesting a new plan. Resolved credentials and raw CLI error output are not
  included in public diagnostics.

### Compatibility

- Upgrade the binary and skill together. Published 0.3.0 binaries do not accept
  the new fields; 0.4.0 supports them. The skill checks actual tool capabilities.
- Compose include, profiles, and extends remain unsupported in any input file.
  Projects whose inputs contain these features still need their existing adapter.

## [0.3.0] - 2026-10-06

This release restores the intended 0.x version sequence. The previously published
`v2.0.1` was misnumbered; it did not mark a 2.x stability or compatibility milestone.
`v0.3.0` includes those fixes and is the supported successor to `v0.2.0`.

### Added

- A local React and TypeScript browser console with shadcn/ui components. Run
  `stackharbor web` to open it on 127.0.0.1:16800; use `--port` to choose a port
  or `--port 0 --no-open` for an available port without opening the browser.
- Independent CLI control of existing workspace sessions: status, start, stop,
  restart, explicit port release, logs and operation lookup. CLI control uses
  private Unix sockets and does not require the browser gateway.
- Workspace and shared-resource inventories, live metrics, bounded event/log
  streaming, operation progress and explicit stale or unavailable state.
- Expiring action plans, single-operation confirmation, identity revalidation,
  cross-workspace resource locking and durable close-result lookup.

### Fixed

- Browser credential rotation cannot be overwritten by late responses. Browser
  writes require JSON, same-origin validation and CSRF protection.
- Close confirmation discloses affected nodes and preserved resources; shared
  resource confirmation includes known references from other workspaces.
- Manual sampling tests no longer race the background observer.
- The complete published skill, including protocol and maintenance references,
  is now in English. Skill version 0.3.0 is tracked independently of the executable.

### Upgrade notes

- Existing v1 and v2 YAML registrations remain supported. Restart workspace
  sessions with the new binary to enable control; older sessions are read-only.
- Noninteractive mutations require `--yes`; use `--dry-run` to review a live
  plan. After an uncertain response, query the operation ID before acting again.
- Closing the Web gateway leaves workspace applications running. Closing a
  workspace preserves persistent and observe-only resources and never deletes
  volumes. Sessions remain foreground processes; this release adds no daemon.
- Release binaries embed the browser assets and need neither Node nor Go at
  runtime. Building from source now requires Node 26.9.0 as well as Go 1.26+.
- Frontend production dependency audit reported no advisories during validation;
  seven high build-tool advisory paths remain documented in docs/web-control.md.

## [2.0.1] - 2026-10-05

**Misnumbered historical release.** Its GitHub release and tag are withdrawn;
`v0.3.0` includes these fixes. Continue using the 0.x release sequence.

### Fixed

- External services with successful readiness probes display `Running ext` on
  the Dashboard, sidebar, and project page. A listener without a readiness
  contract displays `Listening`; failed and unknown observations remain distinct.
- The Dashboard separates the total running service count from the number
  managed by the current session. Observation never adopts process ownership.
- Docker / Colima / SSH forwarded endpoints associate with a unique running
  container by TCP published port within the workspace's configured Compose
  scopes. Its memory and CPU join the existing batched stats sample, even when
  that application container is not registered as an infrastructure resource.
- Ambiguous or replicated container matches, incompatible host bindings, and unrelated host listeners are excluded from
  container attribution; failed stats clear stale metrics independently of readiness.

### Upgrade notes

- Existing v1 and v2 YAML registrations continue to work. Preserve the installed
  binary as a backup, install v2.0.1, and restart StackHarbor to load it.
- External Docker metrics describe the container serving the published endpoint,
  not a sum of workers or other containers in the application.
- Missing listeners remain stopped; installation does not start applications.

## [0.2.0] - 2026-10-05

This release adds live container resource metrics and commands for finding and
closing existing workspace sessions. Existing v1 and v2 registrations continue
to work without a YAML migration.

### Added

- Docker memory and CPU usage on the Dashboard, infrastructure details, and
  Docker panel. Samples target running container IDs in batches; v2 sampling is
  limited to registered Compose resources.
- `stackharbor sessions` and `sessions --json` to list active workspace sessions
  with their workspace path, PID, terminal, TTY, and start time when observable.
- `stackharbor sessions --focus PID` to locate an active session in macOS Terminal.
- `stackharbor kill` and `kill --root PATH` to request normal shutdown of the
  selected workspace's session and its session-owned services.

### Changed

- Opening an occupied workspace reports its existing session and attempts to
  locate its macOS Terminal tab. Other terminals and Linux receive session
  details for manual navigation.
- GitHub release notes contain only the selected version's changes and upgrade
  guidance. Download archives include these notes alongside the full changelog.
- Release packaging uses the source version by default and rejects a mismatched
  version or a missing, duplicate, empty, or undated changelog entry.
- Bundled agent guidance covers session management, scoped container metrics
  troubleshooting, and selective skill updates from the public repository.

### Fixed

- Available Docker resources no longer show blank memory and CPU fields simply
  because they have no host process tree. Valid zero values remain visible;
  failed samples clear stale values and report a reason without changing the
  separately observed container health or availability.
- Closed sessions and leftover lock files are excluded from the active-session
  list. Session shutdown verifies process identity and lock ownership before
  sending a signal.

### Upgrade notes

- Keep existing workspace and service YAML files; this release does not change
  their schema. Restart StackHarbor to load the new executable.
- The installer intentionally refuses to overwrite an existing executable.
  Preserve the old binary in a backup location before installing v0.2.0, or
  install into a separate directory and update your PATH.
- The release provides macOS and Linux archives for arm64 and amd64, plus a
  `SHA256SUMS` manifest. Verify the matching archive before installation.

### Known limitations

- Docker metrics use periodic `docker stats --no-stream` sampling. The background
  observer triggers every two seconds; command duration affects the actual
  interval. This release does not maintain a continuous Docker stats stream.
- Docker CLI memory usage differs from host process RSS: on Linux, the CLI
  subtracts cache from container memory usage. CPU usage can exceed 100%.
- Automatic window location supports macOS Terminal; other terminals and Linux
  can use the reported PID and TTY. Window automation may require macOS permission.
- Windows, background supervision, automatic restart, and hot reload remain
  unsupported. macOS binaries are not Apple-notarized.

## [0.1.0] - 2026-10-05

Initial public release.

### Added

- Protocol v2 explicit resource/task/service DAG, dependency conditions, task completion and blocked results.
- Checked migrations with PostgreSQL target locks, verification, frozen inputs and structured drift diagnostics.
- Dependency-order navigation, scoped persistent-resource controls and bounded operation/attempt history.
- Read-only plan and explicit doctor checks and explicit task run/history commands; v1 registrations remain supported.

- Shared up/down project and Docker navigation; left/right selects containers.
- Docker engine preflight and recovery guidance in the agent skill.
- English and Chinese guides with project philosophy and real macOS Terminal screenshots.
- Runnable Harbor Café example and a sidebar divider for terminals without background colors.
- Verified GitHub release installer, Make build/demo commands, and automated release publishing.

- One-time user command installer; launch with `stackharbor` from a project root and use its default workspace automatically.
- macOS/Linux foreground service manager with project YAML registrations and optional workspace imports.
- Bounded monorepo discovery, dependency ordering, manual start/stop/restart and exclusive root sessions.
- Dashboard, project/service logs, port ownership, process RSS/CPU and loopback readiness.
- Owned process identity checks, observed descendant cleanup, bounded logs and terminal exit restoration.
- Read-only discovery/validation JSON, safe init drafts, portable demos and reusable registration skill.
- Four platform archives; native macOS and Linux runtime verification. Detached daemons and container ownership are outside this release.

[Unreleased]: https://github.com/szhjia/stackharbor/compare/v0.10.6...HEAD
[0.10.6]: https://github.com/szhjia/stackharbor/compare/v0.10.5...v0.10.6
[0.10.5]: https://github.com/szhjia/stackharbor/compare/v0.10.4...v0.10.5
[0.10.4]: https://github.com/szhjia/stackharbor/compare/v0.10.3...v0.10.4
[0.10.3]: https://github.com/szhjia/stackharbor/compare/v0.10.2...v0.10.3
[0.10.2]: https://github.com/szhjia/stackharbor/compare/v0.10.1...v0.10.2
[0.10.1]: https://github.com/szhjia/stackharbor/compare/v0.10.0...v0.10.1
[0.10.0]: https://github.com/szhjia/stackharbor/compare/v0.9.3...v0.10.0
[0.9.3]: https://github.com/szhjia/stackharbor/compare/v0.9.2...v0.9.3
[0.9.2]: https://github.com/szhjia/stackharbor/compare/v0.9.1...v0.9.2
[0.9.1]: https://github.com/szhjia/stackharbor/compare/v0.9.0...v0.9.1
[0.9.0]: https://github.com/szhjia/stackharbor/compare/v0.8.0...v0.9.0
[0.8.0]: https://github.com/szhjia/stackharbor/compare/v0.7.0...v0.8.0
[0.7.0]: https://github.com/szhjia/stackharbor/compare/v0.6.1...v0.7.0
[0.6.1]: https://github.com/szhjia/stackharbor/compare/v0.6.0...v0.6.1
[0.6.0]: https://github.com/szhjia/stackharbor/compare/v0.5.0...v0.6.0
[0.5.0]: https://github.com/szhjia/stackharbor/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/szhjia/stackharbor/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/szhjia/stackharbor/compare/v0.2.0...v0.3.0
[2.0.1]: https://github.com/szhjia/stackharbor/commit/4b690f938c3cf4aab52f9cd6e7bce562d50dae90
[0.2.0]: https://github.com/szhjia/stackharbor/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/szhjia/stackharbor/releases/tag/v0.1.0
