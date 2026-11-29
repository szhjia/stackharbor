# Web design system

## Source of truth

`src/styles/tokens.css` owns colors, typography, spacing, radii, borders, shadows,
layout dimensions, overlay layers, motion and responsive boundaries. `index.css`
only imports the framework, tokens and application styles. `src/styles/app.css`
contains reusable layout rules and consumes tokens; it must not define raw visual
values. Tailwind semantic utilities and application CSS resolve to the same token
values. The former generated light palette and later application override have
been consolidated; `.dark` overrides semantic colors in the same file.

The shared spacing unit is 4px. Typography has three everyday sizes and two
exceptions for headings and key numbers. The default body is `sm` (12px); users
can choose `md` (13px) or `lg` (14px) in Settings. The choice is saved as
`stackharbor.font-size` and applied to `html[data-font-size]` before React renders.
Tailwind utilities and application CSS consume `--type-body` and
`--leading-body`, so ordinary text changes together. The compact table rows,
navigation, header and page gutters leave more room for data.

| Use | Token | Size / line height |
| --- | --- | --- |
| Auxiliary text, table labels, badges, small controls | `--type-sm` / `text-xs` | 12px / 18px |
| Body, table values, menus, ordinary buttons | `--type-body` / `text-sm` | 12, 13 or 14px / 18, 20 or 22px |
| Emphasized text, mobile input text | `--type-lg` / `text-base` | 14px / 22px |
| Section headings and brand | `--type-heading` | 18px |
| Page headings and key statistics | `--type-page`, `--type-stat` | 24px |

Keep ordinary content in the first three sizes. Use color and weight before
introducing another size. Headings and statistics are the only larger exceptions.
This follows Ant Design's guidance to keep non-display typography to 3–5 sizes,
while choosing a denser 12px default for this data-heavy console.

| Change | Token family / example |
| --- | --- |
| Brand, surfaces, text, borders, status | `--primary`, `--card`, `--muted-foreground`, `--destructive` |
| Sidebar and independent log output | `--sidebar`, `--sidebar-foreground`, `--log-surface`, `--log-foreground` |
| Font sizes, weight, tracking | `--type-sm`, `--type-body`, `--type-lg`, `--font-weight-heading`, `--tracking-table` |
| Padding and gaps | `--spacing`, `--space-3`, `--space-6` |
| Card/control shape | `--radius`, `--radius-panel`, `--control-radius-sm` |
| Shell, tables and overlays | `--sidebar-expanded-width`, `--info-popover-width`, `--dialog-max-width` |
| Layering, shadows, animation | `--z-overlay`, `--shadow-md`, `--motion-fast` |

Shared controls list their transition properties explicitly and use `duration-(--motion-fast)`; do not use `transition-all` or hard-coded easing. Reduced-motion behavior remains centralized in `app.css`. Sidebar collapse applies immediately without width, label, or menu-geometry transitions, so items cannot jump during the interaction.
| Responsive boundaries | `mobile` / `desktop` (640px), `summary-stack` (760px), `compact` (900px) |

Spacing aliases derive from `--spacing` (e.g. `--space-3 = 3 × --spacing`).
Quarter steps preserve existing fine spacing without repeating numbers in pages.
Use an existing size first; add a new size only when it has a distinct purpose.
Structural values such as `0`, `100%`, `1fr`, flex/grid counts and Radix runtime
geometry remain structural CSS. Media queries cannot consume CSS custom
properties, so Tailwind custom variants define their boundaries in the token
file; layouts use `@variant mobile` etc.

## Shared components and coverage

| Component | Responsibility | Consumers |
| --- | --- | --- |
| `Panel` | Surface, border and card radius | Summary cards, workspace summary, plan review sections |
| `DefinitionList` | Semantic `dt`/`dd` entries; details/grid/inline layouts | All entity popovers and summary metrics |
| `InfoPopover` | Trigger, accessibility label, hover timing and portal surface | `WorkspaceInfo`, `ResourceInfo`, `NodeInfo` |
| `WorkspaceLink` | Compact workspace name, full-path title and exact-session route | Workspace rows and resource ownership references |
| `AdminTable` | Toolbar, sticky table header, scroll region and pagination | Applications and all `DataList` consumers |
| `DataList` | TanStack column rendering, filtering and empty states | Terminal sessions, resources, tasks, dependencies, operations |
| `MetricValue` | Consistent CPU/memory cells, including unknown values | Resource and node tables |

The shell uses a 192px desktop sidebar, a 64px icon rail and a sticky 52px
header with breadcrumbs, connection status and refresh. `AdminTable` adapts
the phrase-atlas management table to StackHarbor’s existing table primitives
and tokens. Filters sit above the table frame and pagination stays outside
the scroll region. Apply search and sort to all loaded rows before slicing
by page. The route stores nondefault `page` and `size` values so direct links,
reloads and log navigation restore the list.

The Applications table identifies rows by exact session and service. Workspaces
shows configured workspaces in catalogue cards and terminal sessions in a
table. Runtime Diagnostics shows one row per physical process or container
with expandable ownership.

The three entity popovers share interaction timing in `InfoPopover`; these are
Radix behavior settings, distinct from CSS transition duration tokens. API polling,
expiry and stale-state timings are business behavior and are not design tokens.

## Adding or changing a page

1. Use existing UI primitives and shared components before creating new markup.
2. Use semantic color utilities (`bg-card`, `text-muted-foreground`, `border-border`)
   and token-backed spacing/type utilities. Application CSS uses `var(--...)`.
3. Put a genuinely new visual value in `tokens.css`; do not add hex colors,
   numeric inline styles or arbitrary pixel/rem utilities to a page.
4. Change shared table density, popover presentation or card layout in the shared
   component/style rather than patching individual routes.
5. Run the checks below. The architecture test rejects raw CSS visual dimensions,
   raw JSX palette/arbitrary size utilities and unresolved application variables.

## Verification

From `web/`:

```sh
rtk npm run typecheck
rtk npm test -- --run
rtk npm run build
rtk node ../scripts/web-assets.mjs validate
```

The browser check uses intercepted fixture API responses and rejects unexpected
mutations. It does not operate on live workspace services. Start a Vite dev or
preview server, then run:

```sh
rtk npm exec -- vite --host 127.0.0.1 --port 5174
rtk node src/test/design-system.browser.mjs /tmp/stackharbor-design-system
```

Set `DESIGN_SYSTEM_URL` to check a different local URL. The script checks Applications, Workspaces, Runtime Diagnostics,
Operations, Settings and exact-session routes at
1440/900/760/640/390/320px, saves desktop/mobile screenshots, checks document
overflow and runtime errors, and exercises the application log pane, shared
popovers, review dialogs, focus return and sidebar toggles. It also mutates spacing, typography,
primary color and radius tokens to prove propagation through both application
CSS and utility components, and checks dark surface separation. Targeted checks
verify sticky table geometry, URL pagination, cross-page selection and log navigation.
Other targeted checks
verify light-sidebar contrast and log-surface independence, the five-second stale
boundary, SSE-driven operation refresh with disconnected fallback, localized
table names and column scopes, and explicit/reduced motion. `result.json` groups
these outcomes and records API request counts and screenshot paths.

The existing React tests continue to cover connection recovery, routing, stale
state, unknown metrics, ownership, log targets and confirmation safeguards. The
browser fixture checks presentation and interactions. The real gateway check in
\`src/test/live-control.browser.mjs\` exercises application controls and logs.

Node action menu items carry the initiating button's focus key. A review may open
before the menu's closing animation ends; the focused menu item then disappears.
Sharing the key lets `PlanDialog` return focus to the current action button after
close, including after a data refresh. The browser check reproduces this path
with screenshots and waits for focus restoration rather than assuming it is
synchronous.

## Console preferences

The sidebar footer links to `/settings`, including in the collapsed desktop
layout and mobile navigation. `PreferencesProvider` owns English/Chinese,
system/light/dark appearance and text-size choices, saved under `stackharbor.language`,
`stackharbor.theme` and `stackharbor.font-size`.
System appearance is the default when no valid choice is stored; it follows
`prefers-color-scheme` changes while selected. Explicit light/dark choices
ignore system changes. Changes apply immediately; unavailable storage still
permits in-session changes.
`lib/translations.ts` holds Chinese interface text. Translate labels at render
boundaries and keep route keys, protocol values, workspace identities and log
content unchanged. Date formatting follows the selected language.

The settings route can render before inventory discovery completes. Desktop
integrations appear below the interface preferences. The macOS app shows live
status and maintenance controls, and the browser points users to that location.
The browser
check also covers its footer placement, keyboard input, reload persistence and
light/dark layouts at desktop and mobile sizes. `resolvedTheme` exposes the
provider's resolved appearance to one root Sonner `Toaster`, avoiding a second
system-theme listener. Inventory, request and operation-result notices use
stable IDs at bottom-right; collection errors take precedence over the generic
partial-observation notice. Full-page authentication errors retain their inline
recovery action.

## Applications and workspace management

Applications / 应用 starts at \`/\` and shows one row per service in an available
or retained workspace snapshot. The row prioritizes identity, state, observed
ports, web controls and logs. An application uses the exact session ID and node
ID. A service can have several processes, which appear in Runtime Diagnostics.
State and port labels expose stale observations and external ownership. An
application requires positive readiness evidence before it is labeled ready.

The sidebar also contains Workspaces / 工作区, Operations / 操作记录, and
Settings / 设置. Workspaces handles the catalogue,
recovery, exact session closure, and access to advanced task and dependency
controls. Runtime Diagnostics stays addressable at \`/resources\` and has a
workspace-scoped entry on the session page. Application actions show their
accepted outcomes in the same view and link to Operations.

Desktop layouts put the selected application's details next to the table.
Narrow layouts show the details at full content width and restore focus and
scroll position on return. Logs open at \`/applications/:sessionID/:target/logs\`.
The breadcrumb returns to the list with the same search, workspace and status
filters. Older log URLs redirect to the exact application log page.

## Daily diagnosis flow

Lists keep their search in `q`, so reload and browser Back restore the filter.
Each page supplies searchable identity, display names and translated state labels;
service/task searches also include ports and reasons, and operation searches
include actions and target outcomes. Search is a normalized, case-insensitive
substring match. Lists show the matched/total count and a clear-search control.
Resources additionally use `kind=process|container` and `sort=memory|cpu`;
numeric sorts put unavailable samples last and do not modify inventory order.

Application batch selection starts from an exact session and retains the count
of items outside the current filter. Task and dependency selection is scoped to
the corresponding session tab. Mutations require a fresh session and plan
review. Application details expose release review for an occupied declared port
when the session offers it.

Logs support text/stream filters and copying the visible retained output.
Scrolling upward freezes the view while collection continues; the new-entry
count and jump-to-latest action restore following. Auto-scroll stays within the
log container. Switching the exact session/target resets viewing controls.

Operation rows show workspace, creation/update times, exact-target log links and
bookmarkable `session`/`operation` lookup parameters. While SSE is live, inventory
events invalidate operation queries without timer polling; disconnected sessions
use a five-second fallback, and failed exact lookups retain bounded exponential
backoff. Terminal operations stop refreshing. This browser tab retains up
to 100 accepted operation identities in session storage across reloads, including
when a session leaves discovery. These are lookup keys, not cached success
claims, approval credentials or permanent history. Results still depend on the
gateway/session retention contract; storage failures preserve in-memory use.

At mobile widths, service/task records use compact identity/status/action grids
and larger touch areas instead of repeating every table label vertically.
The initial empty state supplies a copyable foreground-session command.

## Build dependency boundary

Route pages load through `React.lazy` and standard dynamic `import()` while the
shared shell remains mounted. Vite uses Oxc for JavaScript minification and
Lightning CSS for CSS minification; `cssCodeSplit` remains enabled. The build
runs `scripts/web-bundle-budget.mjs`, which requires multiple JavaScript chunks
and rejects any chunk larger than 500 kB. Keep route boundaries before adding
manual vendor chunks; formatting remains outside Vite's responsibilities.

The shadcn CLI is not an application dependency. Copied UI components use the
unchanged, licensed stylesheet at `vendor/shadcn/tailwind.css`; see its README
for the pinned source version and checksum. Asset freshness includes this vendor
directory. Full frontend checks audit production and development dependencies
and reject high/critical advisories. Component-generation tools must be reviewed
separately before use; do not restore an unpatched CLI dependency chain.

### Workspace counts and closing sessions

Workspace node totals include every non-task node (services and registered resources).
“Ready services” counts only `running`: `started` proves process liveness and
`available` describes a resource, neither claims service readiness. Unknown
snapshots remain unknown, distinct from a known empty snapshot. These labels
preserve the existing count behavior.

The workspace table intentionally provides discovery and inspection. Close one
session from its workspace detail page, reviewing that exact session's plan.
There is no cross-workspace bulk-close control; independent session outcomes
must never be presented as one atomic operation.
