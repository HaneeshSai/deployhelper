# deployhelper

A self-hosted deploy control panel for cheap VPS boxes (₹175/mo tier and
similar) that doesn't use Docker. It manages the same things you'd
otherwise do by hand over SSH — installing Node/Java/Postgres/Caddy,
generating systemd services, linking domains, receiving GitHub webhooks
and re-deploying — through a UI with live streamed logs, instead of
hunting through `journalctl` after the fact.

## How it's built

- `agent/` — Go daemon (`deployhelperd`). The only thing that needs to
  run on the VPS. Exposes a REST + WebSocket API, stores state in SQLite,
  and shells out to install tools / write systemd units / configure
  Caddy / run deploy scripts, streaming output live.
- `web/` — React + Vite dashboard that talks to the agent.
- `site/` — the static Next.js landing page, styled after the cartd site, and
  the home of `install.sh` and the release downloads. The sign-in/register pages
  are parked in `site/app/_auth` (private folder, not routed) until accounts return.
- `scripts/install.sh` — one-shot installer for a fresh VPS
  (`curl ... | sudo bash`).

No Docker anywhere in the loop — apps run as plain systemd services.

## Local development

Everything at once (Turborepo): `npm install && npm run dev`. That first
starts a private dev Postgres (`.local/pg`, port 5433, no sudo, never touches
a system Postgres), then the agent on :8099, the dashboard on :5173 and the
site on :3000. Stop the database with `npm run db:stop`
(`db:start` / `db:status` also exist). The agent reads `agent/.env`; copy
`agent/.env.example` if it's missing.

## Folders on the server

```
/var/lib/deployhelper/           0700  agent state (DEPLOYHELPER_DATA_DIR)
  deployhelper.db                      apps, settings, deploy history
  logs/<job>.log                       output of every install and deploy
  keys/<app-id>/id_ed25519(.pub)       per-app deploy key (0600)
  ssh/known_hosts                      git host keys, pinned on first use
  bin/git-askpass                      hands an access token to git
/srv/deployhelper/apps/          0755  app checkouts (DEPLOYHELPER_APPS_DIR)
  <app-name>/repo/                     the git checkout; builds and the app run here
```

Secrets (keys, tokens, settings) live under the data folder and never under
the apps folder. In local development the data folder is `agent/data` and the
apps folder is `agent/data/apps`. App names are lowercase letters, digits and
hyphens, because they become folder and service names.

## Private repositories

Each app picks how the agent reads its repository:

- **SSH deploy key (recommended):** the agent generates a read-only ed25519 key
  for that app only. Add its public key as a deploy key on the repository
  (GitHub: Settings, Deploy keys), then press "Test access". A deploy key
  can't reach any other repository, never expires, and can be rotated from the
  app page.
- **Access token:** a personal access token over HTTPS, for hosts or setups
  where deploy keys are awkward. It's stored in the agent's database and given
  to git through the environment, never on a command line or in `.git/config`.
- **Public:** no credentials.

Pasting either an `https://` or a `git@host:owner/repo` URL works; it's
rewritten to suit the method. Repository URLs are validated before they reach
git (no option-like values, no `ext::` or `file://`). The agent's ssh ignores
`~/.ssh/config` and agents, and git's credential helpers are disabled, so a
deploy behaves the same on every server and never saves a token to disk.

## Publishing apps on domains

Each app can be published in one of three shapes, matching how a hand-written
Caddyfile usually looks:

- **Backend / API:** `reverse_proxy localhost:PORT` on its own (sub)domain.
- **Frontend:** the folder the build produces (for example `dist`) served with
  `try_files {path} /index.html` and `file_server`.
- **Frontend + API on one domain:** `/api/*` goes to a backend app (or a port)
  and everything else to the built files.

Add a `www.` twin with one checkbox. deployhelper writes the blocks into your
real Caddyfile (`DEPLOYHELPER_CADDYFILE`, default `/etc/caddy/Caddyfile`), but
only between its own `# BEGIN/END deployhelper managed sites` comments. Your
hand-written sites are never touched. Every change is checked with
`caddy validate` first, the previous file is backed up (last ten kept in the
data folder), and if Caddy refuses to reload the old file is put back. A domain
that one of your hand-written blocks already serves is refused with Caddy's own
message.

You add the DNS record; the app page lists exactly which A records to create and
then checks them: whether each name points at this server (or at Cloudflare's
proxy), whether the service and its port answer, and whether the HTTPS site
responds. If the service is down, its live logs are shown right there. Set
`DEPLOYHELPER_PUBLIC_IP` if the server's public address can't be detected.

Frontends and backends stay separate apps. Environment variables are edited per
app (with a paste-a-`.env` shortcut) and are exported while the build runs, so a
frontend can read its backend address, such as `VITE_API_URL`. They reach the
service through an owner-only `EnvironmentFile`, never inline in the world-readable
unit. A static frontend needs no start command or service.

## Logs, metrics and ports

- **Logs:** the Logs page and each app's "Live logs" button follow a service's
  system journal live over a WebSocket (apps, the agent, Caddy, PostgreSQL,
  nginx), with a filter, follow, clear and download. Deploy and install output
  is streamed and kept separately, per run.
- **Metrics:** the agent samples CPU, memory, load, network and disk from
  `/proc` every 5 seconds and keeps the last hour in memory (a restart clears
  it). Each app shows its systemd state, memory, CPU and restart count.
- **Ports and firewall:** shows what is listening and whether it is public or
  local only, and manages simple port rules through ufw or firewalld. Turning
  the firewall on always opens SSH and the panel's own port first, and those
  rules can't be closed from the UI. Reading or changing rules needs root, so
  off a server it asks for your sudo password each time.

## Tools, custom tools and the terminal

The System page installs a built-in catalog (git, Node, Java, Go, Rust,
Python, Bun, PostgreSQL, Caddy, nginx, a firewall) using the package manager
of the distro you confirm. Go, Rust and Bun use their official installers, so
they behave the same on every distro. Built-in Install buttons stay disabled
until a distro is confirmed.

Anything else goes in as a custom tool: a name, an optional check command
(exit 0 = installed) and your own install command, saved in SQLite and shown
in the same table. For one-offs, the Terminal page is a full shell in the
browser (a PTY over WebSocket, xterm.js). It runs as the user the agent runs
as, which is root on a standard install, behind the same login and origin
checks as everything else. Opens and closes are logged with the account's
email. Only 5 can be open at once.

## Databases

The Databases page is a built-in PostgreSQL manager, so nobody needs
Beekeeper or psql: create and drop databases, create roles and reset their
passwords, one-click "new app database" (a database plus an owning user with
a generated password and a connection string), browse and sort table rows,
see column and index structure, create and drop tables, and a SQL editor that
runs statements one at a time like psql. It is plain Go against PostgreSQL
(`agent/internal/pgadmin`), not Prisma, which is an app-side ORM and can't
create databases or roles.

"Connect PostgreSQL" creates a `deployhelper_admin` superuser and adds
password rules for it and for a `dh_apps` group to `pg_hba.conf` (a
`.deployhelper.bak` copy is kept). On a server the agent runs as root and
does this directly. On a dev machine the console asks for your sudo password,
uses it once to run those steps as the `postgres` user, and never stores or
logs it. Wrong passwords are capped at 2 per 15 minutes because PAM commonly
locks the whole account after 3. Alternatively set `POSTGRES_ADMIN_URL` in
`agent/.env` to a superuser URL. Built-in installs on the System page use the
same sudo prompt when the agent isn't root. The accounts
database the agent itself uses can't be dropped from the UI. The SQL editor
runs as a superuser, so like the terminal it is full control of the server.

## Accounts

Logins live in Postgres (`DATABASE_URL`), separate from the agent's SQLite
state. Passwords are bcrypt-hashed and sessions are random tokens stored as
SHA-256 hashes, sent in an HttpOnly cookie. The whole management API and the
log WebSocket require a session; only `/api/auth/*` and the GitHub webhooks
(which verify an HMAC) are open.

Sign-up collects name, email, phone, country, whether the account is personal
or for a company (company name, role, size, website), what they plan to
deploy, how they found the product, and a marketing opt-in. Only name, email
and password are required, plus the company name for company accounts. The
allowed dropdown values live in `agent/internal/api/register.go` and
`site/lib/options.ts` and must stay in sync. New columns are added to an
existing `users` table automatically at startup.

The first account created becomes the owner. Further sign-ups are refused
unless `DEPLOYHELPER_ALLOW_SIGNUP=true`, because every account can run
commands on the server. There are no roles yet. The site and dashboard must
be on the same site (e.g. both on localhost) for the cookie to be shared;
add other origins to `DEPLOYHELPER_ALLOWED_ORIGINS`.

Or run the pieces separately. Terminal 1 (backend):

```bash
cd agent
go run ./cmd/deployhelperd
# listens on :8099, data in ./data
```

Terminal 2 (frontend):

```bash
cd web
npm install
npm run dev
# http://localhost:5173, proxies /api, /webhooks, /ws to :8099
```

Some agent actions (writing real systemd units under `/etc/systemd/system`,
reloading Caddy) need root and a real systemd host — they no-op or return
a warning instead of failing hard when running unprivileged on a desktop,
so the rest of the UI stays testable locally.

## Installing on a server

```bash
curl -fsSL https://deployhelper.haneesh.site/install.sh | sudo bash
```

Run it as root on Ubuntu, Debian, Fedora, Rocky/Alma or Arch (amd64 or arm64).
It downloads the agent and console from the same site and checks their
checksum, installs the agent as the `deployhelper-agent` systemd service, and
installs git, Caddy, Node.js and PostgreSQL through the agent's own `setup`
command. No database or other backend is needed for the agent itself.

There is no login yet, and the console has a root terminal, so the panel listens
on `127.0.0.1:8099` only and the installer prints the SSH command to reach it:

```bash
ssh -L 8099:127.0.0.1:8099 you@your-server   # then open http://localhost:8099
```

Options go after `bash -s --`: `--tools=git,caddy` (or `none`) to choose extras,
`--public` to listen on every interface with no login (only for a quick test on
a server nobody else can reach), `--uninstall` to remove the agent while keeping
`/var/lib/deployhelper`, `/srv/deployhelper/apps` and `/etc/deployhelper`.
Running it again upgrades in place. Because the panel is loopback-only, GitHub
webhooks can't reach it yet.

## Releasing

`npm run ship` builds the console and the agent for linux/amd64 and arm64
(`scripts/release.sh`, output in `site/public/dl`), builds the static site, and
deploys it to Cloudflare as `deployhelper-site` on `deployhelper.haneesh.site`
(`site/wrangler.jsonc`). The installer, the release tarballs and the landing page
are all served from that one site. `npm run release` builds the files without
deploying. Login is switched off with `DEPLOYHELPER_AUTH=off`, which also makes
the agent refuse a non-loopback address and reject requests whose Host isn't
localhost (blocking DNS rebinding); remove it to use accounts again (needs
`DATABASE_URL`).

## Status

Early scaffold. Working: publishing apps through Caddy with DNS and health checks, env vars, a Postgres manager, custom tools and an in-browser terminal, sign-in/register with Postgres-backed sessions, system tool detection/install, app registration,
git-based deploys with live log streaming, systemd unit generation,
Caddy domain linking, GitHub webhook receiver with HMAC verification,
deploy history. Not yet built: provisioning app databases from the UI,
firewall/port management UI, roles/invites, password reset, SSH
key/deploy-key generation flow.

## License

[MIT](LICENSE)
