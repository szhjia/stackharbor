# StackHarbor

**A lightweight, local development console for humans and coding agents.**

See which services and ports are running. Start your apps without remembering their commands. Keep control of what starts and stops.

[简体中文](README.zh-CN.md) · [Releases](https://github.com/szhjia/stackharbor/releases) · [Agent skill](skills/stackharbor/SKILL.md) · [Contributing](CONTRIBUTING.md)

[![Checks](https://github.com/szhjia/stackharbor/actions/workflows/check.yml/badge.svg)](https://github.com/szhjia/stackharbor/actions/workflows/check.yml)
[![Release](https://img.shields.io/github/v/release/szhjia/stackharbor)](https://github.com/szhjia/stackharbor/releases/latest)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)
[![skills.sh](https://skills.sh/b/szhjia/stackharbor)](https://skills.sh/szhjia/stackharbor/stackharbor)

## Development and design philosophy

AI coding tools make it easier to turn ideas into applications, but each app adds startup commands, ports, logs, and dependencies to manage. StackHarbor brings those apps together in your terminal, so you spend less time looking up commands and switching terminal tabs.

- **Keep daily development lightweight.** Use one local terminal program and readable configuration, with no hosted control platform to set up.
- **Keep existing project workflows.** Register the foreground commands your apps already use, keeping their languages, package managers, and startup contracts.
- **Make running state clear.** Show observed services, listening ports, port ownership, and logs. When a measurement is unavailable, show it as unknown. Keep session-owned processes and external services distinct.
- **Make operations explicit.** Opening the console starts nothing. Before stopping or restarting dependencies, show what will be affected; before releasing an external port, check the process identity.
- **Respect different lifecycles.** Handle persistent databases, one-time tasks, and long-running services separately. Explicit workspace close cleans up session-owned processes while retaining persistent resources; managed macOS client exit only detaches.
- **Give humans and agents the same contract.** Versioned YAML, machine-readable discovery and validation, read-only plans, and a bundled skill make project setup inspectable and repeatable.

## Core advantages

- **See services and ports in one place.** Find which registered apps are running, who owns their listening ports, and where to read their logs. Port declarations describe the expected listeners; observed ownership and readiness show the current runtime state.
- **Register commands once, reuse them every day.** Save the working directory, command, ports, and dependencies in YAML. Start, stop, or restart through the console without looking up a different command for each app.
- **Bring several projects into one workspace.** Discover project registrations and view them together without changing each project's startup workflow. Unregistered candidates are shown for review and never executed automatically.
- **Work with your coding agent.** The bundled skill helps agents install and register apps with their existing startup commands. Agents can inspect the configuration through JSON discovery, validation, and read-only dependency plans before acting.
- **Run locally with explicit controls.** The console runs on your machine. Starting services requires an explicit action. External services are observed without acquiring permission to stop them, and dependency changes show their impact. Commands still run with your user permissions.

## How StackHarbor differs from related tools

Choose StackHarbor to keep track of a growing collection of local apps: which services and ports are running, how to start each app, and which processes your session owns. It uses existing commands, project registrations, a workspace overview, and explicit lifecycle controls.

| Tool | Main focus | StackHarbor's focus by comparison |
| --- | --- | --- |
| [Process Compose](https://github.com/F1bonacc1/process-compose) | General local process orchestration, including dependencies, health checks, recovery, a TUI, REST API, and MCP integration | Project discovery, reusable registrations, service/port visibility, and explicit session control for daily development |
| [dekit (the next version of mprocs)](https://github.com/pvolok/dekit) | Process management for development and production, with dependency handling, crash recovery, background running, and a CLI for humans and agents | Reusable project registrations, an independent macOS engine and explicit workspace close; Linux retains foreground session ownership |
| [Overmind](https://github.com/DarthSim/overmind) | Procfile-based process management and interactive access through tmux | YAML project registrations and a workspace overview, without requiring tmux |
| [Tilt](https://github.com/tilt-dev/tilt) | A development loop that watches code, builds container images, and updates environments using Kubernetes or Compose | Direct use of existing local foreground commands, with optional Compose resources |

StackHarbor uses a matching CLI and macOS app, does not require tmux, and needs Docker only for apps with Compose resources. It combines project discovery, service and port visibility, reusable commands, and explicit session ownership. Choose the tool that fits your workflow; the related tools also support local operation and coding agents.

## Install

### macOS app

On macOS 14+ (Apple Silicon or Intel), install the signed/notarized DMG from
[Releases](https://github.com/szhjia/stackharbor/releases). Move StackHarbor.app to
`/Applications` or `~/Applications`, then open it. First-launch setup discloses
and installs the matching CLI in `~/.local/bin` and full agent skill in
`~/.agents/skills` after accepting the versioned agreement. Login startup is
optional and defaults off. Existing unowned entries require an explicit backed-up
migration; PATH changes are previewed before application. Agreement, CLI, skill
and PATH choices start selected and remain editable. The inline agreement link
opens its complete text in the system-preferred or selected interface language;
only the explicit installation action applies the choices.

A shared user engine owns macOS sessions. App/terminal/TUI exit leaves services
running; `q`/Ctrl-C detaches. Explicit `stop` or `kill --root ROOT --yes` stops the
selected scope. Login and reboot never replay project starts. See
[desktop setup, recovery and uninstall](docs/desktop.md).

### Linux release binary

Linux arm64/amd64 releases run without Go or Node. Inspect the installer, then
install the latest stable release:

```sh
curl -fsSL https://raw.githubusercontent.com/szhjia/stackharbor/main/scripts/install-release.sh -o /tmp/stackharbor-install.sh
sh /tmp/stackharbor-install.sh
export PATH="$HOME/.local/bin:$PATH"
stackharbor --version
```

The installer checks the release SHA256 manifest and installs to `~/.local/bin`
without sudo, refusing existing commands or symlinks. A pinned release and custom
directory use `sh /tmp/stackharbor-install.sh VERSION BIN_DIR`. On macOS this
script only prints the matching DMG release page and performs no installation.
Historical binary-only installers remain on their original release tags.

Linux archives include `scripts/install.sh` and the complete optional skill.
Inspect the current installation and retain a backup before upgrading. Linux
sessions remain terminal-owned: keep their terminal open. The optional browser
gateway can run separately. `ps` observes process trees; install `lsof` for
listener ownership (unknown if unavailable). Linux uses `xdg-open` for URLs.
Managed applications require their own runtime dependencies. Docker is optional,
for Compose resources only.

Services are refused before launch if process-tree inspection is unavailable.
Allow process inspection in your execution environment and install `ps` (`procps`
on Linux). If inspection fails during shutdown, StackHarbor still refreshes known
process identities and reports that descendant cleanup could not be verified.

### Coding-agent skill

macOS app setup installs the bundled skill. For Linux or a separate skill installation, use the open skills CLI (requires Node.js/npm):

```sh
npx skills add szhjia/stackharbor
```

Public skill page: [stackharbor on skills.sh](https://skills.sh/szhjia/stackharbor/stackharbor). The command above installs the skill directly from this GitHub repository.

Installing the skill alone does not install StackHarbor. For a local skill link from a permanent checkout or extracted release, see the [installation reference](skills/stackharbor/references/installation.md).

## Usage

### Try the bundled demo

With Go 1.26+, Node 26.9.0, Git, and Make installed:

```sh
git clone https://github.com/szhjia/stackharbor.git
cd stackharbor
make demo
```

This builds StackHarbor and opens Harbor Café. Press **s** on the dashboard, review the scope, then confirm to start its services on ports 18281–18282. Review any port conflict before taking action. Press **q** to stop the session-owned processes and exit.

### Interface walkthrough: Harbor Café

[Harbor Café](examples/harbor-cafe) is a small, runnable example created for this guide: a **Menu API** serves three drinks, and an **Order counter** fetches that menu. The counter starts only after the API is ready. Run `make demo`, then press **s** on the dashboard and confirm.

![Live terminal output from Harbor Café](docs/screenshots/harbor-cafe-dashboard.png)

The dashboard answers the everyday questions: which services are running, which ports they listen on, and who owns those listeners. The capture predates v2.0.1. The current **Running 2/2** count includes ready external services; **Session 2** counts services managed by this session. **Running ext** identifies a ready external endpoint, and **Listening** means a listener exists without a readiness probe. **Port owner** identifies the observed listener ownership; memory and CPU come from actual process measurements. **Session events** shows the API becoming ready before the counter starts. This is a real capture from macOS Terminal.

![Order counter logs in macOS Terminal](docs/screenshots/harbor-cafe-logs.png)

Press **↓** to select **Order counter** and read its live logs. Open `http://127.0.0.1:18282/` to fetch the drinks from the API and generate the request log shown here. Press **i** for command/path details, **o** to open the service, and **Home** to return to the dashboard. **q** stops the two session-owned processes and exits.

The UI is English; this explanation is also available in [中文](README.zh-CN.md#界面释义以-harbor-café-为例). For Docker-backed workspaces, select Docker with ↑/↓ and containers with ←/→; `d` is optional. The container panel shows live memory and CPU usage. This café example does not require Docker.

### Register your apps

Run `stackharbor` in a workspace root. It discovers `stackharbor.yaml` files and reads `stackharbor.workspace.yaml` when present. Unregistered manifest candidates are shown for review, never executed automatically.

Place this example in an app directory after confirming that the app uses `pnpm dev` and actually listens on port 3000:

```yaml
version: 2
project: {id: web, name: Web}
context: {cwd: .}
services:
  dev:
    run: {command: [pnpm, dev]}
    ports: [{name: http, port: 3000}]
    ready: {tcp: "127.0.0.1:3000"}
    open: "http://127.0.0.1:3000/"
```

From the workspace root, inspect the registrations, validate them, preview the dependency plan, and open the console:

```sh
stackharbor discover --json
stackharbor validate --json
stackharbor plan start --target web/service/dev --json
stackharbor
```

Ports in YAML describe the application; they do not configure its listener. Commands are argv arrays. Paths resolve relative to the registration file and must stay within the selected workspace. Protocol v2 separates resources, tasks, and services and orders them by dependency; v1 remains supported. See the [v2 protocol](docs/protocol-v2.md) (Chinese), [v1 reference](skills/stackharbor/references/registration.md) (English), and [detailed usage](docs/usage.zh-CN.md) (Chinese).

After registration, use **s / x / r** on the dashboard for all apps, or on a project, service, or container for that selection. Global actions show their scope before confirmation. Shift+S/X/R remain available as global aliases from any page. Opening the console itself starts nothing. Update the registration when your app's startup command or ports change.

### Find and close workspace sessions

Different workspaces can run simultaneously. Managed macOS `run`/`attach` opens
or attaches to the same workspace session; opening starts no application.
`q`/Ctrl-C detaches and keeps services running. Use `stackharbor sessions --json`
to list sessions and `stackharbor sessions --focus SESSION_ID` (or a workspace
root) to attach. The engine PID is shared and cannot select a workspace.

Linux and legacy source sessions remain terminal-owned. Reopening shows the
existing owner and close plan; confirm to close it and reopen, or decline to
preserve it. `sessions --focus PID` locates a legacy macOS Terminal window.
Closing waits for owned services and affects no other workspace; reopening
starts nothing. Unknown or changed identities stop recovery.

Run `stackharbor kill` in a project directory to close that workspace's existing session and clean up its owned services. Other workspaces are unaffected. Use `stackharbor kill --root /path/to/workspace` to select a workspace explicitly.

When an application was started outside StackHarbor, including by a coding agent, `start`/`restart` show any conflicting declared ports, PIDs and commands in one release-and-launch plan. Confirm once to release those listeners and continue the requested action. `--dry-run` previews without stopping anything; noninteractive `--yes` approves the combined plan. Docker/SSH forwarders and unknown process identities remain protected.

### Use with your AI coding agent

With the bundled skill installed, ask your agent:

> Use the stackharbor skill to install StackHarbor on my Mac and register this repository using its existing startup commands.

The skill covers verified GitHub release installation, project discovery, YAML registration, validation, and read-only plans. Humans and agents reuse the same registered startup commands.

For Docker-backed apps, verify `docker compose version` and `docker info` before startup. The skill checks engine readiness and declared container health separately, and can start the existing Docker Desktop when you request local app startup. StackHarbor itself does not launch Docker Desktop. See [Docker preflight](skills/stackharbor/references/docker.md).

### Keyboard controls

| Keys | Action |
| --- | --- |
| ↑/↓ or j/k; Home | Select project or Docker; return to dashboard |
| ←/→ or h/l | Select service/task, container, or log scope |
| s / x / r | Dashboard: start all / stop all / restart running set; elsewhere: control selected scope |
| Shift+S / Shift+X / Shift+R | Global aliases from any page |
| d | Optional shortcut to Docker containers |
| i / o | Toggle details / open service URL |
| PageUp / PageDown / End | Log history or dashboard pages / latest |
| Tab | Switch sidebar/content on narrow terminals |
| ? / Esc | Help / dismiss overlay |
| q / Ctrl-C | Managed macOS: detach; Linux/legacy source: close owned processes and exit |

Stopping or restarting affected dependencies requires confirmation. Persistent resources have separate controls; quitting does not automatically stop Docker containers or delete their data.

## Scope and limits

StackHarbor runs local foreground processes with your user permissions; it is not a sandbox. Explicit workspace shutdown targets session-owned processes, with a shared 30-second cleanup budget. External port conflicts require explicit confirmation before release, with process identity checked again before signaling. Unobservable detached daemons are unsupported.

Readiness probes are loopback-only. Logs are bounded (2,000 lines / 2 MiB per service, 16 MiB per session, plus a 32 MiB engine bound) and terminal control sequences are stripped. RSS may double-count shared pages; process CPU can exceed 100%. External service measurements are read-only. Set `NO_COLOR` to disable colors; `STACKHARBOR_CACHE_DIR` overrides the session-lock/history cache directory.

Docker resource metrics refresh through batched `docker stats` samples. Registered Compose resources and uniquely associated external forwarded endpoints show memory and CPU on the Dashboard, project details, and Docker panel; failed samples display unknown values with a reason. See the [usage guide](docs/usage.zh-CN.md#docker-依赖) for metric semantics.

Windows and automatic project restart after failure are unsupported. macOS app sessions run in the shared background engine; Linux/source legacy sessions retain foreground ownership. Development commands such as `pnpm dev` retain their own file watching and HMR. StackHarbor does not add a watcher to arbitrary commands or rebuild adopted containers; register the project's foreground development watcher for source reload. See [hot reload diagnosis](skills/stackharbor/references/hot-reload.md). Configuration validation does not prove an application's real startup or migration behavior.

## Development and contributing

Source builds retain legacy session lifetimes unless `STACKHARBOR_ENGINE_MODE=managed` is set; production macOS demand launch requires app setup. To build from a checkout, install Go 1.26+, Node 26.9.0 (see `.node-version`), npm and Make:

```sh
make build
make run ARGS="--root /path/to/workspace"
```

| Command | Purpose |
| --- | --- |
| `make build` | Build `dist/stackharbor` |
| `make clean` | Remove the generated root `dist/` directory |
| `make run ARGS="--root /path/to/workspace"` | Build and open your workspace |
| `make demo` | Build and open the portable demo |
| `make install` | Build and install to `~/.local/bin` |
| `make check` | Frontend types/tests/build, Go formatting/vet/tests/race and examples |
| `make release VERSION=0.2.0` | Package Linux arm64/amd64 archives and version-specific release notes; macOS uses `make desktop` |

Successful builds keep only the newest `dist/stackharbor.previous-*` rollback copy. Successful releases also remove archives from other versions after both Linux archives and checksums are present; current Darwin CLI archives are removed. `make clean` removes everything in the root `dist/`; it does not affect the installed command or the frontend bundle under `internal/web/dist/`.

Without Make: `sh scripts/web-build.sh`, then `go build -o dist/stackharbor ./cmd/stackharbor`. Supported delivery paths rebuild and validate the embedded frontend; raw Go builds do not prove bundle freshness.

See [CONTRIBUTING.md](CONTRIBUTING.md), [SECURITY.md](SECURITY.md), and [CHANGELOG.md](CHANGELOG.md). CI checks macOS and Linux. Public macOS delivery additionally requires signed/notarized native DMGs and installation/lifecycle acceptance; packaging alone does not establish release readiness.

## Star history

[![Star History Chart](https://api.star-history.com/svg?repos=szhjia/stackharbor&type=Date)](https://www.star-history.com/#szhjia/stackharbor&Date)

The chart is generated by Star History from public GitHub star data and may take time to reflect new activity.

## License

[MIT](LICENSE). Dependency licenses are included in [THIRD_PARTY_NOTICES](THIRD_PARTY_NOTICES) and `licenses/`.

## Browser and existing-session CLI control

The macOS app embeds the React console and connects through a private native
proxy to its shared Go engine. Linux retains its optional legacy desktop master.
Adding/opening a workspace starts no project services. Closing a managed macOS
client leaves services running; explicit stop/close controls the selected scope.
See [desktop installation and lifecycle](docs/desktop.md).

Run `stackharbor web` for the optional local browser gateway. It defaults to
127.0.0.1:16800; `--port 0 --no-open` prints an ordinary free-port URL. Opening a
browser needs no manual authentication. Stopping the gateway preserves independent
sessions. CLI `status/start/stop/restart/release/logs/operations/kill` uses the same
control contracts. Managed macOS `start --yes` can open a session without a TUI;
accepted writes survive client exit. Noninteractive writes need `--yes`, and
`--dry-run` previews a concrete plan. See [web and CLI control](docs/web-control.md).

## Compose multi-file resources

Protocol v2 accepts ordered `files`, optional `project_directory` and `env_files`, and keeps the existing `file` shorthand. Validation uses the official Compose parser and requires the CLI/plugin, but not a running engine. Plans and container operations reject changed configuration; reopen the workspace after edits. See [fields and examples](skills/stackharbor/references/v2.md#ordered-compose-inputs).
