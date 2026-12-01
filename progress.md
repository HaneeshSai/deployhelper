# Progress

What is done so far. Anything not listed here is in [scope.md](scope.md).

Latest release: `2026.09.24-1705`, live at https://deployhelper.haneesh.site.

## Agent (`agent/`, Go daemon `deployhelperd`)

- Single static binary, pure Go, no cgo. Linux amd64 and arm64.
- REST + WebSocket API, state in SQLite (apps, settings, custom tools, deploy history), additive migrations.
- Serves the console itself, with a proper SPA fallback (refreshing `/apps` no longer 404s).
- `deployhelperd version` and `deployhelperd setup --tools ...`.

## Console (`web/`, React + Vite + TS)

- Pages: System, Apps, App detail, New app, Metrics, Ports, Databases, Database view, Logs, Terminal.
- Same look as the landing site (tokens copied from the cartd admin).
- Full-width layout, error boundary per page, lazy-loaded terminal.
- Copy buttons work over plain HTTP (clipboard fallback, with visible "Copied" / "Press Ctrl+C" feedback).

## Login and existing servers

- Owner password login: one password, bcrypt-hashed in SQLite, no Postgres needed. Set it with `install.sh --password`, `deployhelperd passwd [--stdin]`, or on first visit; changeable from the console. Sign-in screen, change-password dialog, 30-day sessions that a password change ends.
- First-visit setup on a network-reachable panel needs a one-time setup code (log + `<data>/setup-code`). On loopback it needs none, but only for a request that really came to a loopback name with no proxy headers, so DNS rebinding and a reverse proxy on the same machine can't claim the first password. Choosing it is atomic: two simultaneous setups can't both succeed.
- Password guessing is limited: 8 wrong passwords per address per 15 minutes and 60 overall per hour (a signed-in browser is unaffected).
- Hardening: anti-framing, no-sniff and no-referrer headers and no caching of API answers; header-read and idle timeouts against slow clients; request paths are quoted in the log; the CORS allow-list is empty unless `DEPLOYHELPER_ALLOWED_ORIGINS` is set; a banner warns when the console is used over plain HTTP from another machine.
- Deploys: one per app at a time; a push during a deploy queues exactly one more run behind it. Webhook sources that keep sending bad signatures are cut off for a minute.
- Sites & apps page: scans the Caddyfile and, for frontends, finds the build folder, project folder, framework, GitHub repo, branch, commit and last update (read from `.git`, git never run; tokens in remote URLs removed); for backends, the listening program and its systemd service (system or user service, Docker, or none) and dead proxies. Sidebar renamed: "Sites & apps" and "Backends".
- Adopt a found frontend: "Deploy from deployhelper" on the Sites page opens the New app form prefilled (repo, branch, folders, lockfile-based install/build, nvm setup). Deploys pull into the existing checkout as the folder's owner (never as root in somebody else's repo), keep the checkout's own remote, never delete untracked files and check the served index.html. Install/build commands are multi-line boxes.
- Auto-deploy: webhook receiver now acts only on a push to the tracked branch (ignores other events, branches, deletions), accepts json and form-encoded payloads, and keeps a per-app delivery log (app page, Recent deliveries). Existing backends are adopted by their systemd unit (restarted by name after the deploy as the agent (the owner-run script can't), checked active, failed with the journal otherwise; never written or removed). New git access method "server's own access" (root's SSH key/credentials). Bulk "Auto-deploy" page creates apps for every found frontend and backend and shows each payload URL and secret; the sites scan now traces backends to their service, working folder, framework and Prisma use.
- Safe on servers that already run things: every install script detects an existing Node, PostgreSQL, Caddy, Go, Rust or Bun (PATH, systemd service, listening port, usual folders such as nvm and /usr/local/go) and leaves it alone; Caddy is skipped when another web server holds ports 80/443. The Go installer used to `rm -rf /usr/local/go` when Go wasn't on root's PATH; it now stops first.
- Console domain: `install.sh --domain=NAME` (or asked in a terminal) shows the DNS record and server IP, reuses or installs Caddy, checks DNS at the end, then adds one site for the console (HTTPS by Caddy, console stays on loopback). Needs the password. System page panel and `deployhelperd domain set|clear|show` change it later. Real visitor addresses come from X-Forwarded-For behind the proxy (rate limits no longer shared), HSTS over HTTPS.
- The webhook domain forwards only `/webhooks/*` and answers 404 elsewhere (it relied on the login-off Host check, which the password login doesn't have).
- `deployhelperd passwd` and `domain` read `/etc/deployhelper/agent.env`, so run by hand they use the server's data folder, not `./data`.
- Start commands are escaped for systemd (`%` and `$` doubled), so `date +%Y` or `$PORT` in a start command reaches the shell intact. App folders are limited to safe characters and checked through symlinks. Caddyfile writes (Caddy page and app publishing) are serialised.
- Services page: every systemd service with state, boot state, unit file, details, start/stop/restart/reload/enable/disable and live log; guard rails for the console itself, ssh, dbus and networking.
- Caddy page: parses the real Caddyfile (hand-written sites too), maps sites to apps, edits/adds/removes hand-written blocks or the whole file, with validate + backup + rollback, backups list and restore.
- Databases discovery: PostgreSQL, MySQL/MariaDB, Redis and MongoDB detected (installed, running, port, public or local), plus SQLite files in app folders.
- Apps folder: a changeable default apps folder (System page), a server folder picker with "create folder", and a Browse button on New app. Delete only removes folders deployhelper created.

## Distros and tools

- Distro detection from `/etc/os-release` (Ubuntu, Debian, Fedora, Rocky/Alma, Arch) with a manual confirm.
- Package managers: apt, dnf, pacman.
- Built-in catalog: git, Node, Java, Go, Rust, Python, Bun, PostgreSQL, Caddy, nginx, firewall.
- Go, Rust and Bun use their official installers so they behave the same everywhere.
- Custom tools: name, optional check command, own install command, saved in SQLite.
- In-browser terminal (PTY over WebSocket, xterm.js), max 5 open, open/close logged.
- Sudo-password prompt when the agent is not root (never stored or logged; wrong attempts capped to avoid PAM lockouts).

## Apps and deploys

- Register an app: repo URL, branch, install/build/start commands, port, runtime presets (static preset needs no start command or port).
- Deploy streams live output; every run's log is kept.
- systemd unit generated per app, with env through an owner-only `EnvironmentFile`.
- Deploy script runs one command per line under `set -e`, so a failed `git fetch` fails the deploy (regression-tested).
- Deploy history per app.
- GitHub webhook receiver with HMAC verification, and every attempt (unknown app, bad signature, ignored ref, deploy started) is now logged so a 401 from GitHub shows up in `journalctl -u deployhelper-agent`.
- A "Webhook domain" setting (System page): point one domain at the server and deployhelper adds a Caddy site that proxies only `/webhooks/*` to the agent, without opening the rest of the panel. The app page shows the real payload URL and the secret (copy buttons), instead of just a bare relative URL.
- Edit an app after creating it: branch, runtime, install/build/start commands and port. A port change on a published app also rewrites Caddy (rolled back if Caddy refuses). If a running service is affected, the page offers "Update service now".
- Start, stop and restart from the app page. Stop also disables the service, so it stays off after a reboot; start re-enables it. Asks for the sudo password off a server.
- Delete cleans up: takes the site out of Caddy, stops and removes the systemd unit, deletes the deploy key and env file, and optionally deletes the code folder. Only the folder deployhelper created is ever removed; a folder you chose is left alone.
- Env var editor with a paste-a-`.env` shortcut; reserved names refused; exported during builds so `VITE_API_URL` and similar work.
- Static frontends need no service.
- Build memory protection: `NODE_OPTIONS=--max-old-space-size` sized automatically from RAM plus swap (keeps a user's own value), and builds run with a higher OOM score than the agent.

## Private repositories and folder layout

- Per-app ed25519 SSH deploy key generated in Go, or an HTTPS access token, or public.
- "Test access" runs `git ls-remote`.
- Token passed via `GIT_ASKPASS` and environment, never on a command line or in `.git/config`.
- git and ssh isolated from the user's setup (credential helpers off, `~/.ssh/config` and agents ignored, host keys pinned on first use).
- Repo URLs strictly validated (`ext::`, `file://`, option-like values refused).
- Layout: `<data>/` (0700) for db, logs, keys, ssh, env, backups; `<apps>/<name>/repo` for checkouts; app names limited to `[a-z0-9-]`.

## Publishing on a domain (Caddy)

- Three site shapes: backend proxy, static frontend, frontend + `/api/*` on one domain. Optional `www.` twin.
- Edits only the marked `# BEGIN/END deployhelper managed sites` section of the real Caddyfile; hand-written sites untouched.
- Each change: `caddy validate`, backup (last 10 kept), write, reload, and automatic restore if the reload fails.
- Domain validation; clashes with hand-written blocks surface Caddy's own error.
- DNS check (1.1.1.1 and 8.8.8.8, Cloudflare proxy detection), local port probe, HTTPS probe, static `index.html` check, systemd state.
- Live logs shown right on the app page when the service is down.
- Public IP detection with `DEPLOYHELPER_PUBLIC_IP` override.

## Databases (native PostgreSQL manager)

- One-click "Connect PostgreSQL" (`deployhelper_admin` superuser, `dh_apps` group, scram rules in `pg_hba.conf` with a backup).
- Create/drop databases, roles CRUD with password reset.
- One-click app database: database + owning role + generated password + connection string.
- Table list, structure and indexes, sortable rows, create and drop tables.
- SQL editor that runs statements one at a time (handles quotes, comments and `$$`).
- Audit log lines for admin actions.

## Logs, metrics, ports

- Live `journalctl -f` over WebSocket for apps, agent, Caddy, PostgreSQL, nginx; filter, follow, clear, download.
- Metrics from `/proc` (CPU, memory, load, network, disk), one hour of history in memory, per-app systemd stats.
- Listening ports with public vs local classification.
- Firewall through ufw or firewalld; SSH and panel ports opened first and protected from removal.

## Access control

- Login is off by design for now (`DEPLOYHELPER_AUTH=off`): every request is user "local".
- Off-mode safeguards: binds `127.0.0.1:8099` by default, loopback Host check against DNS rebinding, `--public` is an explicit opt-in.
- Built and parked for later: Postgres-backed accounts (bcrypt, hashed session tokens, HttpOnly cookie, CORS allowlist, Origin check, login rate limit), first-account-is-owner, and a rich sign-up form (name, phone, country, company details, plan, source). Login pages live in `site/app/_auth`.

## Release and install

- `npm run release` builds linux amd64 and arm64 tarballs, `SHA256SUMS` and `VERSION`; `npm run ship` also builds and deploys the site.
- `install.sh`: verifies checksum, installs binary, console and systemd unit, sets up git/Caddy/Node/Postgres, waits for health, prints the SSH-tunnel hint.
- Flags: `--tools=`, `--public`, `--no-swap`, `--uninstall`. Re-running upgrades in place.
- Auto swap: a 2 GB swap file on servers under 2 GB RAM with no swap (skipped on low disk). Agent unit has `OOMScoreAdjust=-500`.
- Upgrade proven to keep data: apps, env vars, deploy key fingerprint and custom `agent.env` lines survive.

## Website and hosting

- Static Next.js 16 landing site (Tailwind 4) on Cloudflare Workers static assets, `deployhelper.haneesh.site`.
- Serves the landing page, `install.sh` and `/dl/*` releases from one deployment.

## Monorepo and dev

- npm workspaces (`web`, `agent`, `site`) plus Turborepo; `npm run dev` starts everything.
- Private dev Postgres (`.local/pg`, port 5433, no sudo) started automatically.

## Verification

- 26 Go test files, all passing, including tests for editing, service control and delete cleanup (using stand-in `systemctl`, `caddy` and `sudo`).
- Real components used where possible: real `caddy` validating a Caddyfile shaped like the author's, real `sshd` and git http-backend for private-repo tests, ephemeral Postgres clusters.
- Installer swap logic covered by `scripts/install_test.sh` (8 checks, stand-in commands).
- Run for real on one server so far: an Ubuntu VPS (about 936 MB RAM, PostgreSQL 16). The upgrade to `2026.09.24-1705` and the `test-react` redeploy are still to be confirmed there.
- Stand-ins only (not yet exercised on a real machine): `sudo`, `systemctl reload`, `ufw`/`firewalld`, `journalctl`, and package installs on Debian, Fedora, Rocky and Arch.
- No tests for the React console or the site, and no CI pipeline yet.
