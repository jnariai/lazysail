# Spec: Sail project manager

Status: implemented on branch `feat/sail-manager` (2026-11-20). See the
decisions log at the end for where the code differs from the first draft.

## Goal

From the TUI and the CLI, manage Laravel Sail projects under `~/Projects`:
see what is running, `sail up`/`down` any project, run any `sail` command
(including long-running ones like `npm run dev`), and prepare the project
itself (`.env`, `bootstrap/app.php`, `vite.config.*`) so its `.test` domains
work without manual steps.

lazysail runs in a Linux terminal inside WSL only. Nothing in this feature
depends on Windows Terminal or any Windows-side shell. The browser and the
hosts file stay on Windows, as today.

## Non-goals

- Laravel apps that aren't Sail, plain `docker compose` stacks, Herd, Valet.
- Editing any file other than `.env`, `bootstrap/app.php`, `vite.config.*`.
- Removing code edits on `remove`.
- Running on Windows Terminal, tmux integration, or opening new terminals.

## Breaking change to a stated principle

The README promises that `add` "never edits your project". This feature
replaces that with: **`add` edits your project only after showing a diff and
getting a yes, refuses on uncommitted changes to the touched files, and backs
up `.env`.** README, `add --help` and the TUI help must be updated in the same
change.

## 1. Detection

A project is **Sail** when all of these hold:

- it is a Laravel project as detected today (`laravel.Inspect`)
- `composer.json` has `laravel/sail` in `require` or `require-dev`
- `vendor/bin/sail` exists
- `compose.yaml`, `compose.yml`, `docker-compose.yml` or `docker-compose.yaml` exists

Non-Sail Laravel projects keep today's behaviour (domains only). The TUI
shows them without a run-state marker; Sail actions on them report
"not a Sail project".

`laravel.Project` gets `Sail bool` and `ComposeFile string`.

## 2. Ports

### Variables

The managed variables are `APP_PORT`, `VITE_PORT`, plus every
`${FORWARD_*_PORT:-default}` reference found in the compose file's `ports:`
entries (e.g. `FORWARD_DB_PORT`, `FORWARD_REDIS_PORT`,
`FORWARD_MAILPIT_PORT`, `FORWARD_MAILPIT_DASHBOARD_PORT`,
`FORWARD_MEILISEARCH_PORT`, `FORWARD_MINIO_PORT`,
`FORWARD_MINIO_CONSOLE_PORT`). The default after `:-` is the variable's
**base**.

### Slot allocation

Each managed project gets a slot `N ≥ 1`, stored in `state.json` and never
reused while the project is managed. The value for a variable is
`base + N`, except:

| Variable | Base |
|---|---|
| `APP_PORT` | 8000 |
| `VITE_PORT` | 5173 |
| any `FORWARD_*_PORT` | its compose default |

Slot 1 for `pranilhas`: `APP_PORT=8001`, `VITE_PORT=5174`,
`FORWARD_DB_PORT=3307`, `FORWARD_MAILPIT_DASHBOARD_PORT=8026`, ….

Slot choice: the lowest `N` for which no resulting port collides with another
managed project's ports or with a port currently listening on the host
(excluding this project's own running containers). Give up after N = 99.

### Existing values

For each variable:

1. If `.env` sets it explicitly **and** no other managed project uses that
   value **and** it is not 80/443, keep it.
2. Otherwise use the slot value.

The original value (or "unset") of every variable lazysail writes is saved
in `state.json` so `remove` can restore it.

### Changing ports on a running project

Containers only pick up new ports when they are recreated. After writing
`.env`, if the project is running, ask "Restart now? (sail down && sail up -d)".
Until the published ports match `.env`, the project shows **restart needed**.

## 3. Project edits

Done by `add` (CLI and TUI `a`), and by a re-apply on a drifted project.

### Flow

1. Build the full plan: state change, proxy routes, hosts entries, and the
   new content of each file.
2. If any file to be edited has uncommitted git changes (`git status
   --porcelain -- <file>` is not empty), stop with a message. `--force`
   skips this check. Projects without git skip it.
3. Show a unified diff of every file change plus the domain list. Ask once.
   `--yes` skips the prompt; `--dry-run` shows it and exits.
4. Back up `.env` to `storage/logs/lazysail.env.bak` (overwritten each time;
   git-ignored by Laravel, unlike a file next to `.env`).
5. Write files atomically (temp file + rename, preserve mode).
6. Apply proxy + hosts + state as today.

If step 6 fails, the file edits stay and the error says so; running `add`
again is idempotent.

### `.env`

- `APP_URL=https://<label>.test`
- `VITE_APP_URL=https://vite.<label>.test` (read by the Vite block; the name
  your existing projects already use)
- every managed port variable (section 2)

Edit in place: replace the existing line for a key, keeping comments, order
and quoting style; append missing keys at the end under a
`# lazysail` comment. `envfile` gets a `Set(path, map[string]string)`
writer with tests for quotes, `export`, inline comments and CRLF.

### `bootstrap/app.php`

If it doesn't contain `trustProxies`, insert
`$middleware->trustProxies(at: '*');` as the first statement inside the
`->withMiddleware(function (Middleware $middleware) { … })` closure.
If that closure can't be found (customized file), don't edit; show the
manual step as today.

### `vite.config.{js,ts,mjs,mts}`

Insert once a `server` block driven by env, so later changes only touch
`.env`:

```js
server: (() => {
    const env = loadEnv(process.env.NODE_ENV ?? 'development', process.cwd(), '');
    const vite = new URL(env.VITE_DEV_SERVER_URL);
    const app = new URL(env.APP_URL);
    return {
        host: '0.0.0.0',
        port: Number(env.VITE_PORT ?? 5173),
        strictPort: true,
        origin: vite.origin,
        allowedHosts: [vite.hostname],
        cors: { origin: app.origin },
        hmr: { host: vite.hostname, protocol: 'wss', clientPort: 443 },
    };
})(),
```

Rules:

- Insert right after the opening `defineConfig({`. Add `loadEnv` to the
  existing `from 'vite'` import, or add the import.
- If the config already has a `server:` key, or `defineConfig` isn't called
  with an object literal (e.g. a function), **don't edit**; show the manual
  step.
- Already patched = contains the marker comment `// lazysail` placed on the
  block. Never patch twice.

### `remove`

Restore the saved original values in `.env` (delete keys that were unset
before). Leave `trustProxies` and the Vite block in place: without
`VITE_DEV_SERVER_URL` the block must fall back safely, so the block uses
`env.VITE_DEV_SERVER_URL ?? 'http://localhost:' + port` and the same for
`APP_URL`. Shows a diff and asks, like `add`.

## 4. Service subdomains

Sail services with a browser UI get `<service>.<label>.test` when the service
is in the compose file. Built-in map:

| Service | Subdomain | Upstream port variable |
|---|---|---|
| `mailpit` | `mailpit.<label>.test` | `FORWARD_MAILPIT_DASHBOARD_PORT` |
| `meilisearch` | `meilisearch.<label>.test` | `FORWARD_MEILISEARCH_PORT` |
| `minio` | `minio.<label>.test` | `FORWARD_MINIO_CONSOLE_PORT` |
| `typesense` | `typesense.<label>.test` | `FORWARD_TYPESENSE_PORT` |
| `soketi` | `soketi.<label>.test` | `FORWARD_SOKETI_METRICS_SERVER_PORT` |
| `selenium` | — (no UI) | — |

The port comes from the variable's value after allocation. A service whose
variable isn't in the compose file is skipped with a warning.

`state.Site` gets `Services map[string]int` (name → port). `State.Routes()`
and `State.HostsEntries()` include them. The Windows hosts file has no
wildcards, so each subdomain is its own entry; adding or removing a service
causes one UAC prompt, same as today.

`vite` stays reserved; a compose service named `vite` is ignored.

There is no per-project opt-out and no custom service mapping. The compose
file is the control: remove a service from it and its subdomain disappears
on the next `add`. Add an opt-out only when someone asks for one.

## 5. Run state

Read from Docker, not from `sail ps`:

```
docker ps -a --filter label=com.docker.compose.project.working_dir=<dir> \
  --format '{{json .}}'
```

Per service: name (`com.docker.compose.service`), state, health, published
ports. Project state:

- **▶ running**: every service that exists is running
- **◐ partial**: some are running
- **■ stopped**: none running or no containers
- **restart needed**: running, but a published port differs from `.env`

One `docker ps` call per refresh for all projects (filter on the
`com.docker.compose.project` label existing, group by `working_dir`), not one
per project. This fits in the existing 5 s refresh.

## 6. Commands

All commands run `vendor/bin/sail <args>` with the project directory as the
working directory.

### Lifecycle commands (`up -d`, `down`, restart)

They need no input, so they run in the background like lazydocker does, and
the TUI stays usable:

- Started as a child process (`vendor/bin/sail up -d`, etc.) with stdout and
  stderr merged and streamed line by line into the project's **output
  pane** (section 7).
- The list shows a spinner on that project while it runs. Other keys keep
  working, and other projects can run lifecycle commands at the same time.
  A second lifecycle command on the same project is refused while one is
  running.
- On a non-zero exit, the output pane opens automatically and a flash shows
  the last error line. On success, a flash `✓ pranilhas up`.
- Output is kept in memory per project (last 1000 lines) until the TUI
  quits. Nothing is written to disk.
- Quitting the TUI while one runs asks first; if confirmed, the child gets
  SIGINT (compose stops cleanly).
- Restart (`R`) is `down` followed by `up -d` in the same output stream.
- The CLI (`lazysail up/down`) runs them in the foreground with Docker's own
  output, as it does today for `proxy up`.

### Interactive commands

`shell`, `tinker`, `artisan migrate`, and anything typed in the `:` prompt:
the TUI hands the terminal over with `tea.ExecProcess`, the command runs in
the foreground, and the TUI comes back when it exits.

### Background dev process (`npm run dev`)

Started detached inside the app container, in its own session, so it
survives the TUI quitting and can be stopped with its children (Vite spawns
esbuild etc.):

```
sail exec -d laravel.test setsid sh -c \
  'echo $$ > storage/logs/lazysail-dev.pid;
   exec npm run dev >> storage/logs/lazysail-dev.log 2>&1'
```

Files live in `storage/logs/`, because:

- the process runs in the container and can only write to the bind mount;
- Laravel's `storage/logs/.gitignore` is `*`, so both files are already
  ignored (checked on a real Sail project; `storage/framework/.gitignore`
  lists specific files only, so it is not used);
- the host reads the log directly through the bind mount, no `docker exec`.

Behaviour:

- `d` toggles it. Running = the pidfile exists and
  `sail exec laravel.test kill -0 <pid>` succeeds. Stop =
  `sail exec laravel.test kill -TERM -- -<pid>` (the whole process group),
  then remove the pidfile. A pidfile whose process is gone counts as
  stopped and is overwritten on the next start.
- Each start truncates the log, preceded by a `--- started <time> ---` line.
- Status (dev badge) is checked on refresh, only for running projects.
- The dev process dies with its container. lazysail records
  `DevWanted: true` in `state.json` when you start it with `d` and `false`
  when you stop it with `d`. After lazysail's own `up -d` or restart
  finishes, it starts dev again if `DevWanted` is true. A `sail up` run
  outside lazysail does not restart it (the TUI shows the badge as off).
- `dev` is only offered when `package.json` has a `dev` script.

The service name `laravel.test` is the Sail default; read it from
`APP_SERVICE` in `.env` if set, as Sail does.

## 7. TUI

### List

`● active / ● drifted / ○ available / ○ unsupported` stays. A second column
shows run state for Sail projects: `▶`, `◐`, `■`, plus `↻` for restart
needed and a small `dev` badge when the background dev process is running.

### Detail pane

Adds a **Services** section: service, state/health, published ports, and the
subdomain if any. Adds the ports from the slot with their source (kept /
slot).

### Keys (new)

| Key | Action |
|---|---|
| `U` | `sail up -d` (offers to add first if the project isn't managed) |
| `S` | `sail down` (asks) |
| `R` | restart (`down` + `up -d`) |
| `d` | start/stop background `npm run dev` |
| `l` | output pane: tabs **sail** (lifecycle output) and **dev** (dev log); `tab` switches, `esc` closes |
| `s` | `sail shell` |
| `T` | `sail tinker` |
| `m` | `sail artisan migrate` |
| `:` | prompt for any `sail …` command; ↑/↓ cycles this project's history |

Existing keys stay; `u` / `t` (proxy up / trust) keep their meaning, so the
new ones use capitals where they clash. The help line must show both.

`:` history: last 20 commands per project, in
`~/.local/state/lazysail/history.json` (not `state.json`).

### Up on a project that isn't managed

Ask: "Add https://<label>.test first? This assigns ports and edits files."
Yes → the `add` flow (diff + confirm), then `up -d`. No → plain `sail up -d`
with the current `.env`.

## 8. CLI

```
lazysail up    [proj]               # sail up -d
lazysail down  [proj]               # sail down
lazysail ps                         # run state of every Sail project
lazysail sail  [proj] -- <args…>    # any sail command, foreground
lazysail dev   [proj] [start|stop|logs]
```

`[proj]` is a directory name under the projects root or a label; omitted, it
is the project in the current directory. `add` gains `--yes` and `--force`;
`--dry-run` now also prints the file diffs.

## 9. State changes

`state.json` version 1 → 2. Migration: existing sites get the next free slot
**without** touching their `.env` until the next `add`, so upgrading never
edits a project silently.

```go
type Site struct {
    Label    string
    Dir      string
    Slot     int
    AppPort  int
    VitePort int
    Ports    map[string]int     // every managed variable → value
    Original map[string]*string // value before lazysail, nil = unset
    Services map[string]int     // subdomain service → port
    DevWanted bool              // restart npm run dev after lazysail's up/restart
    AddedAt  time.Time
}
```

## 10. Testing

- `envfile.Set`: comments, quotes, `export`, CRLF, append block, idempotency.
- compose parsing: `${FORWARD_X_PORT:-1234}` in short and long `ports:` forms.
- slot allocation: kept vs slot values, collisions, 80/443, host-busy ports
  (inject a port checker).
- `bootstrap/app.php` patch: stock Laravel 11 and 12 files, already patched,
  custom file → no edit.
- vite patch: js/ts, existing `loadEnv` import, no `vite` import, existing
  `server:` → no edit, function-form `defineConfig` → no edit, idempotent.
- git-dirty guard and `--force`.
- `remove` restores `.env` exactly (round-trip test).
- run-state grouping from canned `docker ps` JSON.
- state v1 → v2 migration.
- Fixtures: a copy of a fresh `laravel new` + `sail:install --with=mysql,redis,mailpit`.

- lifecycle runner: streaming into the buffer, 1000-line cap, refusal of a
  second command on the same project, SIGINT on quit (fake `sail` script).
- dev: pidfile alive/stale/missing, `DevWanted` restart after up.

## Decisions log

- 2026-11-20: `up -d`/`down`/restart run in the background with a streamed
  output pane (lazydocker-style), not by taking over the terminal.
- 2026-11-20: dev pid and log in `storage/logs/` inside the project, started
  with `setsid` and stopped by process group.
- 2026-11-20: dev is restarted automatically after lazysail's own up/restart.
- 2026-11-20: no opt-out for service subdomains; the compose file decides.
- 2026-11-20 (implementation): the Vite block reads `VITE_APP_URL`, which
  pranilhas already uses, instead of a new `VITE_DEV_SERVER_URL`. Without it
  the block falls back to host/port only, so `vite build` never throws.
- 2026-11-20 (implementation): `.env` diffs mask the values of unchanged
  context lines; a dry run printed a real API token otherwise.
- 2026-11-20 (implementation): the `.env` backup lives in
  `storage/logs/lazysail.env.bak`, because `.env.lazysail.bak` is not in
  Laravel's `.gitignore` and could be committed with its secrets.
- 2026-11-20 (implementation): the dev process is started, checked and
  stopped with `docker exec -u sail` on the app container found by
  `docker ps`, not through `vendor/bin/sail` (faster on every refresh, and
  `sail exec` would run as root and needs `-T` without a TTY).
- 2026-11-20 (implementation): no eager state migration. v1 sites load as
  is and get a slot on their next `add`; saving writes version 2.
- 2026-11-20 (implementation): Sail project edits only apply to Sail
  projects; other Laravel projects keep the print-only steps.
- 2026-11-20 (implementation): in the TUI, `d` no longer removes (only `x`
  and `delete` do); it toggles the dev process.
- 2026-11-21: the product is renamed from lazydomain to **lazysail**, one
  tool. Module `github.com/jnariai/lazysail`, binary `lazysail`, proxy
  `lazysail-caddy`, config `~/.config/lazysail`, hosts markers
  `# BEGIN lazysail`. Existing installs migrate without re-trusting:
  the config dir is moved on first run, `proxy up` removes the old
  container and copies its volumes (same CA), the old hosts block is
  replaced on the next write, and install.sh/`update` delete the old binary.
  All old names live in `internal/legacy`.
