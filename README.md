# lazysail

A terminal UI for Laravel Sail projects in WSL2: see what is running, start
and stop any project, run any `sail` command, keep `npm run dev` going in the
background, and serve each project at a trusted `https://<project>.test`
(plus `vite.` and `mailpit.` subdomains) in your Windows browser.

> Status: MVP. Formerly **lazydomain**; see [Coming from lazydomain](#coming-from-lazydomain).
> TUI plus `list`, `add`, `remove`, `up`, `down`, `ps`, `sail`, `dev`,
> `doctor`, `proxy up/down` and `trust`. Laravel projects that aren't Sail
> get domains only.

## How it works

```
Windows browser ──► my-app.test → 127.0.0.1   (Windows hosts file, managed block)
                ──► 127.0.0.1:443             (WSL localhost forwarding, NAT mode)
                ──► lazysail-caddy            (Docker, network_mode: host, TLS from its local CA)
                ──► 127.0.0.1:<APP_PORT>      (port your Sail app publishes)
```

| Piece | Where | Notes |
|---|---|---|
| Proxy | `lazysail-caddy` container | Config is pushed via the admin API on `localhost:2019`; `--resume` keeps routes across reboots. |
| CA | `/data` volume of the proxy | Trusted once in Windows (`Cert:\CurrentUser\Root`) and in WSL. Deleting the volume creates a new CA. |
| DNS | Windows hosts file | Only the block between the `# BEGIN lazysail` and `# END lazysail` markers is touched. |
| Names | Project directory name | Normalized to a DNS label: `My_App` → `my-app.test`, plus `vite.my-app.test`. |

## Requirements (MVP)

- WSL2 on Windows 11 with `systemd=true` in `/etc/wsl.conf`. Both networking
  modes work: in `nat` Windows reaches the proxy through localhost forwarding,
  in `mirrored` Windows and WSL share `127.0.0.1`.
- Docker Engine and the compose plugin inside the distro
- Laravel 11+ projects under `~/Projects`

## Install

Run inside your WSL distro (Linux amd64 or arm64):

```bash
curl -fsSL https://raw.githubusercontent.com/jnariai/lazysail/main/install.sh | sh
```

The script downloads the latest release, verifies it against the release's
`checksums.txt`, and installs `lazysail` to `~/.local/bin`. It never uses
sudo. Options:

```bash
curl -fsSL https://raw.githubusercontent.com/jnariai/lazysail/main/install.sh | LAZYSAIL_VERSION=v0.1.0 sh
curl -fsSL https://raw.githubusercontent.com/jnariai/lazysail/main/install.sh | LAZYSAIL_INSTALL_DIR=/usr/local/bin sh
```

Other ways to install:

```bash
go install github.com/jnariai/lazysail/cmd/lazysail@latest   # Go 1.24+
make install                                               # from a clone, to ~/.local/bin
```

### Update

```bash
lazysail update            # latest release
lazysail update v0.2.0     # a specific version (also works to downgrade)
```

It downloads the release, verifies it against `checksums.txt`, replaces the
binary in place and, if the proxy is running, runs `lazysail proxy up` with
the new version so proxy changes take effect. Re-running the install one-liner
also upgrades, but does not refresh the proxy.

### Uninstall

```bash
lazysail uninstall
```

or, with the same one-liner used to install:

```bash
curl -fsSL https://raw.githubusercontent.com/jnariai/lazysail/main/install.sh | sh -s -- --uninstall
```

After you type `yes`, it removes, in this order:
1. every `*.test` entry it added to the Windows hosts file (one UAC prompt)
2. its root certificate from Windows (a confirmation dialog) and from WSL (sudo)
3. the proxy container and its volumes
4. `~/.config/lazysail`
5. the binary itself

Your projects are not touched (use `lazysail remove` first to put back their
`.env` values). If any of steps 1–3 fails, the config and
the binary are kept so you can run it again. Use `--yes` for non-interactive
use. (`make uninstall` only deletes the binary.)

### Coming from lazydomain

lazysail is lazydomain renamed. Install lazysail with the one-liner above
(it removes the old `lazydomain` binary), then run once:

```bash
lazysail proxy up
```

- `~/.config/lazydomain` moves to `~/.config/lazysail` on first run.
- `proxy up` removes the old `lazydomain-caddy` container and copies its
  volumes into the new proxy, so the CA you already trusted keeps working.
  No new `trust` is needed. The old volumes stay until `lazysail uninstall`.
- The `# BEGIN lazydomain` block in the hosts file is replaced by a
  `# BEGIN lazysail` block the next time a domain changes.

### Using it

Then use it from any directory, for example inside a project:

```bash
cd ~/Projects/my-app && lazysail add
```

## Usage

### TUI

```bash
lazysail
```

Projects are listed on the left (● active, ● drifted, ○ available, ○ unsupported).
For Sail projects a second marker shows the containers: ▶ running, ◐ partial,
■ stopped, ↻ restart needed (ports changed), and a `dev` badge while
`npm run dev` runs in the background. The right panel shows the selected
project's domains, its containers and the project changes that are still
missing.

| Key | Action |
|---|---|
| `↑`/`↓`, `j`/`k` | move |
| `a` | add the selected project (or re-apply a drifted one) |
| `x` | remove (asks for confirmation) |
| `o` | open `https://<name>.test` in the Windows browser |
| `D` | doctor checks |
| `u` / `t` | `proxy up` / `trust` (runs in the terminal, then returns) |
| `r` | refresh (it also refreshes every 5 seconds) |
| `q` | quit (asks first while a sail command is running) |

Sail projects only:

| Key | Action |
|---|---|
| `U` | `sail up -d` (offers to add the project first if it isn't served yet) |
| `S` | `sail down` (asks) |
| `R` | restart: `sail down` then `sail up -d` |
| `d` | start or stop `npm run dev` in the background |
| `l` | output pane: **sail** tab (up/down/restart output) and **dev** tab (dev log); `tab` switches, `pgup`/`pgdn` scroll |
| `s` / `T` / `m` | `sail shell` / `sail tinker` / `sail artisan migrate` (in the terminal, then returns) |
| `:` | type any sail command, e.g. `npm run build`; `↑`/`↓` recalls this project's last 20 |

`U`, `S` and `R` run in the background and stream into the output pane, so
the TUI stays usable and several projects can start at once. If one fails,
the pane opens by itself.

### CLI

```bash
lazysail proxy up    # one-time: start the shared Caddy proxy, generates the local CA
lazysail trust       # one-time: trust the CA (one Windows dialog + sudo in WSL)
lazysail doctor      # verify every layer

lazysail list                  # Laravel projects in ~/Projects and their status
lazysail add my-app --dry-run  # show routes + hosts block, change nothing
lazysail add my-app            # https://my-app.test + https://vite.my-app.test
lazysail add                   # same, for the project in the current directory
lazysail remove my-app

lazysail up my-app             # Sail: sail up -d (default: current directory)
lazysail down my-app           # sail down
lazysail ps                    # run state of every Sail project
lazysail sail my-app -- artisan migrate
lazysail sail -- npm run build # any sail command, current directory
lazysail dev                   # npm run dev in the background; dev stop | logs | status
```

`add` updates the proxy and the Windows hosts file (one UAC prompt).
`APP_PORT` must not be 80 or 443, since the proxy owns those ports. Running
`add` again for an existing site re-applies it.

### Sail projects

A project counts as Sail when `composer.json` requires `laravel/sail`,
`vendor/bin/sail` exists and it has a compose file. For those, `add` also
prepares the project, so the domains work without manual steps:

- **Ports.** Each project gets a slot N: `APP_PORT` 8000+N, `VITE_PORT`
  5173+N, and every `${FORWARD_*_PORT}` in the compose file its default+N
  (`FORWARD_DB_PORT` 5432+N…). A value you already set in `.env` is kept if
  no other project uses it. So every Sail app can run at the same time.
- **`.env`**: `APP_URL`, `VITE_APP_URL` and the ports.
- **`bootstrap/app.php`**: `$middleware->trustProxies(at: '*');`.
- **`vite.config.*`**: a `server` block that reads the port and domain from
  `.env`, so later changes only touch `.env`. If the config already has a
  `server:` key or isn't `defineConfig({ … })`, it is left alone and the
  change is printed for you to make.
- **Service subdomains**: `mailpit`, `meilisearch`, `minio` (console),
  `typesense` and `soketi` get `https://<service>.<project>.test` when they are
  in the compose file.

Nothing is written before you see a diff and confirm it (`--yes` skips the
question). Unchanged `.env` values are masked in the diff. `add` refuses to
edit files with uncommitted git changes unless you pass `--force`, and copies
`.env` to `storage/logs/lazysail.env.bak` first (git-ignored by Laravel).
If the containers are running with old ports, it offers to restart them.
`remove` puts back the `.env` values it replaced (unless you changed them
since); the `trustProxies` line and the Vite block stay, since they are
harmless without the values.

`npm run dev` started with `d` or `lazysail dev` runs inside the app
container, detached, so it keeps running after you quit. Its log and pid
file are `storage/logs/lazysail-dev.{log,pid}` (Laravel already ignores
that folder in git). It stops with the container; when lazysail itself
brings the containers back up, it starts `npm run dev` again.

Projects that aren't Sail keep the old behaviour: lazysail only prints the
`.env`, `trustProxies` and Vite changes, and never edits them.

State lives in `~/.config/lazysail/state.json` (format version 2: older
lazysail versions refuse to read it once a newer one has saved it). The
`:` prompt history lives in `~/.local/state/lazysail/history.json`.
`list` compares the state with the proxy config, the hosts file and each
project's `.env`, and flags any drift.

## Development build

To try unreleased changes, install the checkout as `lazysail-dev`, next to
the released `lazysail` (it never replaces it). It only builds from a git
clone and needs Go 1.24+:

```bash
git clone https://github.com/jnariai/lazysail && cd lazysail
scripts/install-dev.sh              # or: make install-dev
lazysail-dev                        # the TUI header shows "lazysail-dev dev-<commit>"
scripts/install-dev.sh              # again after each change
scripts/install-dev.sh --uninstall  # or: make uninstall-dev
```

`lazysail-dev` uses the same config, proxy, CA and hosts entries as
`lazysail`: there is only one port 443 and one hosts file, so it is the same
tool running newer code, and both see the same projects. It refuses `update`
and `uninstall`, which would act on the stable install. If the dev build saves
a newer `state.json` format, older releases refuse to read it until they are
updated. `LAZYSAIL_DEV_INSTALL_DIR` changes where it is installed (default
`~/.local/bin`).

## Testing

```bash
make test           # Go unit tests (includes the uninstall flow with faked system steps)
make test-install   # install.sh against a local fake GitHub, under sh and bash
```

`tests/install_test.sh` covers installing the latest or a pinned release,
upgrading, checksum failures, OS/CPU detection and `--uninstall`. It only
touches a temp directory: stub binaries, a minimal `PATH` and a fake `HOME`.
CI runs both suites on every push and pull request.

## Releasing

Releases are built by [GoReleaser](https://goreleaser.com) in GitHub Actions
(`.github/workflows/release.yml`) whenever a `v*` tag is pushed:

```bash
git tag -a v0.1.0 -m "v0.1.0"
git push origin v0.1.0
```

The release contains `lazysail_<version>_linux_{amd64,arm64}.tar.gz` and
`checksums.txt`, which is exactly what `install.sh` expects. To build the
same artifacts locally into `dist/` without publishing, run
`goreleaser release --snapshot --clean`.

## Layout

```
cmd/lazysail          CLI entry point
internal/tui          Bubble Tea interface
internal/sites        add/remove/list use cases shared by CLI and TUI
internal/doctor       read-only environment checks
internal/state        state.json: managed sites → proxy routes + hosts entries
internal/reconcile    apply state (proxy, then hosts, with rollback) and detect drift
internal/laravel      project discovery, composer.lock version, .env ports
internal/envfile      .env parser and in-place writer
internal/sail         Sail detection, compose ports, port slots, run state, dev process
internal/patch        trustProxies and Vite server block patchers
internal/diff         unified diffs for the confirmation step
internal/proxy        Caddy compose file, JSON config builder, admin client
internal/docker       docker CLI wrapper
internal/platform     WSL/Linux detection, PowerShell interop
internal/legacy       old lazydomain names, for migrating existing installs
internal/hostsfile    managed-block parse/replace (CRLF-safe)
internal/names        directory name → DNS label
scripts/install-dev.sh  build this checkout as lazysail-dev
```
