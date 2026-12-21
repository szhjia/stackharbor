# Local browser and CLI control

macOS app installations use a shared unprivileged Go engine. The app, CLI and
browser use the same workspace controls; adding or opening a workspace starts
nothing. Closing macOS clients leaves engine-owned services and accepted
operations running. Linux and default source builds retain foreground terminal
ownership, so keep those workspace terminals open. No automatic project restart,
interactive browser terminal, configuration editor or data deletion is provided.
All platforms run with the current user's permissions. See [desktop setup and
recovery](desktop.md).

## Start a workspace in the background

```sh
stackharbor -d --root /path/to/workspace
stackharbor --daemon --root /path/to/workspace --yes
stackharbor -d --root /path/to/workspace --dry-run --json
```

Daemon mode uses the shared engine and the same startup scope as the dashboard.
Eligible services and opted-in existing containers are direct targets. StackHarbor
starts their declared prerequisites in dependency order. An existing-container
resource requires a matching container. Services keep running after the CLI exits.

The terminal shows the live plan before asking for confirmation. In scripts,
`--yes` approves that plan, including any declared port conflict releases.
`-d --dry-run` previews declared targets and prerequisites without opening an
engine session. Container identity, readiness and port conflicts are checked by
the live plan. A workspace already owned by a foreground terminal must be closed
explicitly before daemon mode can take ownership.

## Start a session, then control it

```sh
stackharbor --root /path/to/workspace
# In another terminal (no Web process is required):
stackharbor status --root /path/to/workspace --json
stackharbor start --root /path/to/workspace --target app/service/api --dry-run --json
stackharbor start --root /path/to/workspace --target app/service/api --yes --json
stackharbor logs --root /path/to/workspace --target app/service/api --follow
stackharbor operations --root /path/to/workspace --json
stackharbor operations --root /path/to/workspace --id OPERATION_ID --json
stackharbor kill --root /path/to/workspace --yes
```

Targets come from `discover --json`; v2 services use `project/service/key`, tasks
use `project/task/key`, resources use `resource/key`. v1 retains its original
IDs. Managed macOS `start --yes` creates/opens its session when needed, submits the
action, then can exit while the engine keeps it running. `stop`, `restart`,
`release` and `kill` select an existing session. Linux/legacy `start` also requires
an existing foreground session.
`plan start` is a configuration preview; `start --dry-run` asks the live session
for its concrete 60-second plan. Review exact targets, affected dependencies,
workspace/session identity, warnings and expiry. Noninteractive mutation requires
`--yes`; `--dry-run` never executes. An affirmative answer approves only that
plan. State or identity changes return conflict (409), requiring a new explicit
plan; expired plans return 410. Resource mutation can be blocked by another
workspace's active consumers. Stop those consumers and replan.

`start` and `restart` use the same combined release-and-launch plans as the TUI
(`release-start` and `release-restart` in JSON plans/operations). A conflicting
declared port shows its PID and command before confirmation. Confirming once,
or passing `--yes` under an authorized scope, releases the exact listeners and
continues the launch. Use `--dry-run` to preview without stopping anything.
Changed listeners invalidate the plan; protected Docker/SSH forwarders and
unknown identities are refused.

Managed macOS `run`/`attach` connects to the existing workspace; `q`/Ctrl-C only
detaches. Opening another terminal can connect to that same workspace session.
If a configuration input changes, run `stackharbor kill --root ROOT` to review and
close that workspace session, then repeat the original command to load the new
configuration. Use roots/session IDs for managed selection; the engine PID is
shared.

On Linux/default source builds, opening an occupied workspace displays its owner and
close plan. Type `y`/`yes` and Enter to close it and reopen here, `f` and Enter to
locate its existing terminal, or Enter/`n` to cancel. Reopening reloads and
validates configuration, starts no applications automatically, and proceeds
only after a successful close. It never repeatedly closes replacement owners.

`release --target NODE --port PORT` releases only an explicitly declared external
port after confirmation and current process-identity checks; it does not start
the service. Observe-only nodes cannot mutate. `--timeout 10m` limits waiting,
not acceptance. A timeout/disconnect may leave an accepted operation running.
Keep its ID and query `operations --id`; do not repeat the action because its
response was lost. CLI exit codes: 0 success, 1 runtime error, 2 invalid input or
confirmation/conflict refusal, 3 unresolved/expired operation result. Each
session retains up to 1000 terminal operations for at most 24 hours; queued and
running operations remain available. The queue accepts at most 100 waiting
operations. Independent application operations can finish out of order.
Concurrent starts share prerequisites. Repeating a direct start on an active
launch returns `operation_conflict`. A scoped stop can interrupt a starting
service after its launch is registered. A session close cancels and drains
outstanding operations before cleanup. Logs are bounded and explicitly report cursor gaps.

## Browser gateway

```sh
stackharbor web
stackharbor web --port 0 --no-open
stackharbor status --all --json
```

The gateway binds only `127.0.0.1`, default port **16800**. `--port` accepts
0–65535; 0 asks the OS for a free port. An occupied port is an error. One gateway
per discovery namespace is reused after owner/endpoint verification. A different
explicit occupied instance port is refused. `--no-open` prints the URL instead
of opening a browser. The process that starts a gateway stays in the foreground;
a reuse invocation prints the same gateway URL and exits. Ctrl-C in its owning terminal
stops the gateway and leaves independent workspace sessions/applications running.

Open the ordinary printed URL in any browser on this machine. No one-use
launch link or manual browser authentication is required. The UI automatically
establishes an HttpOnly, SameSite=Strict session and obtains a CSRF token for
write requests. Idle or restarted browser sessions reconnect automatically;
unknown submission outcomes are never automatically retried. Exact Host/Origin
checks and rejection of cross-site Fetch Metadata remain enforced. Other local
users and programs can access this local control surface; it is not an
OS-user authentication boundary.

Applications shows each workspace service with its status, observed ports, web
controls and logs. A listening port, an externally occupied port and an idle
configured port have distinct labels. Workspaces handles workspace
registration, recovery and session closure. Runtime Diagnostics shows the
physical processes, containers and metrics. Missing measurements show Unknown.
Managed observation targets two seconds while a browser or desktop event stream
is open and ten seconds in the background. Process exits and operation completion
remain event driven. Gateway discovery has a separate polling cadence. More
than five seconds without a valid browser snapshot pauses controls. The app
list shows the last observation time in the affected row. Legacy/unsupported sessions
show read-only metadata. Logs, cursor gaps, transport loss, partial inventory,
unknown submission outcomes and disappeared sessions remain explicit. Browser
refresh can reuse a valid cookie; stream reconnection checks authentication and
revalidates state. A lost acceptance response never authorizes automatic retry.

## Namespaces, ownership and persistence

`STACKHARBOR_CACHE_DIR` selects the discovery namespace for sessions and gateways;
all control commands must use the same value as the target workspace session.
After a verified reboot the engine checks unclean managed workspaces.
Opening waits briefly for a pending check and retries an incomplete scan.
For a workspace that still requires explicit recovery, inspect
`engine recover --root ROOT --dry-run --json`, stop recorded verified processes
within authorized scope, then acknowledge only after manual review of unknown
descendants. See [the separate recovery steps](desktop.md#daily-lifecycle).
Workspace identity uses its canonical real root. Another cache namespace is an
independent registry. Private runtime directories are 0700 and Unix sockets are
0600; long paths use a private shortened socket location. Managed clients connect through the private engine Unix socket; legacy clients
connect straight to each session socket. Neither depends on TCP/Web availability.
Existing PID records are observed, never automatically adopted as managed apps.

Explicit workspace close stops owned processes using the shared 30-second cleanup budget, restores
the terminal, and records a bound completion result. Persistent and observe-only
Compose resources are retained. Explicit stop/restart of a managed resource has
its own confirmation and shared-consumer checks. The session checks active
consumers under the resource locks before executing a stop or restart, for
terminal, CLI and Web clients. Plans distinguish the actual stop scope from
dependencies that are only needed for readiness. StackHarbor never deletes
volumes. Docker identity includes engine endpoint, Compose project, service and
container identity; container replacement invalidates a prior plan. Resource
coverage may be partial when another session or identity is unavailable.

This is a local control surface, with exact Host/Origin checks and loopback
readiness probes. Remote browser/network access, wildcard origins, network
binding and remote session transport are unsupported. A Docker engine endpoint
is checked separately from browser transport; a remote Docker context does not
make the browser remotely accessible. Review the selected engine before mutation.

## Build from source and develop the UI

Release binaries embed the actual React console and need neither Node nor Go at
runtime. Source builds require Go 1.26+, Make, and Node **26.9.0** (locked in
`.node-version`) with npm. `web/package-lock.json` pins npm dependencies and
copied shadcn/ui components reside in `web/src/components/ui`.

```sh
make build
make check
make release VERSION=0.3.0  # must match source version/release notes; packages only
```

Supported Make/scripts paths run `npm ci`, build the real Vite bundle, and
validate its generated manifest (source digest, release version, session
protocol, index and bundle SHA256). `make check` also runs TypeScript, frontend
tests, Go formatting/vet/all tests/race, and independent example modules. Missing
assets fail Go embedding; mismatched manifests fail validation. Raw `go build`
can reuse an existing bundle and does not prove source freshness; always use the
supported pipeline for delivery. CLI packaging builds the frontend once before
cross-compiling Linux arm64/amd64; native macOS app packaging bundles its matching
engine and requires signed/notarized DMGs for public delivery. Cross-compilation verifies packaging,
not another platform's runtime behavior. License texts ship in `licenses/`.

For UI development start an independent gateway, then Vite with its exact port:

```sh
stackharbor web --port 0 --no-open --dev-origin http://127.0.0.1:5173
# Read the actual gateway port from its owning registration/production URL.
STACKHARBOR_WEB_PROXY=http://127.0.0.1:GATEWAY_PORT npm --prefix web run dev
```

For a convenient known port, use `--port 16800` and
`STACKHARBOR_WEB_PROXY=http://127.0.0.1:16800`. Vite binds 127.0.0.1:5173 with a
strict fixed port. Open the ordinary URL printed by the opt-in gateway. Vite
proxies `/api` to that exact backend; browser Origin is preserved. Only an exact
`http://127.0.0.1:PORT` development origin is accepted. An existing gateway with a
different explicit development origin refuses reuse; stop its owning process and
restart with the intended mode. Omitting `--dev-origin` reopens its real backend
URL. Production retains same-origin checks.

The application builds without the shadcn CLI. Its installed component sources
and the byte-for-byte shadcn 4.21.1 stylesheet in `web/vendor/shadcn/` are kept
locally with their MIT license. This removes the build-only dependency chain
`shadcn → fast-glob / ts-morph → micromatch → braces`, affected by
GHSA-vfj7-8cjw-p6xm (uncontrolled recursion on deeply nested brace patterns).
There is no published patched braces version as of 2026-10-09; a forced shadcn
downgrade or an audit suppression is not used.

`scripts/web-build.sh --check` audits the complete dependency tree, including
development dependencies, and fails on high/critical advisories. Run
`npm --prefix web audit` when updating dependencies. If component generation is
needed, first review the CLI's current dependency audit in an isolated temporary
environment; do not automatically reintroduce it into application dependencies.
See `web/vendor/shadcn/README.md` for stylesheet provenance and update checks.

## Browser navigation

The console opens on Applications (\`/\`). Search, workspace scope, status and
the selected application's details are addressable in the URL. Application logs
open at \`/applications/:sessionID/:target/logs\`, with a breadcrumb back to the
filtered application list. \`/workspaces\` opens Workspaces. Exact session URLs
(\`/workspaces/:sessionId\`) provide session closure, tasks, dependencies and
session logs. The session page links to scoped Runtime Diagnostics
(\`/resources\`), and \`/operations\` opens action outcomes.

Existing service searches open the filtered application list. Service log
bookmarks resolve to the exact application's logs. Exact session links report
ended sessions, and browser Back, Forward and reload restore the selected route.
Unknown console paths show a page-not-found message.
