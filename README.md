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

**It is safe on a server that already runs things.** Before installing a tool it
looks for an existing one in every way it can: the command on the PATH, a systemd
service, a listener on its port, and the usual folders (nvm/volta/fnm for Node,
`/usr/lib/postgresql` and `/var/lib/postgresql` for PostgreSQL, `/usr/local/go`,
rustup, bun, `/etc/caddy`). Anything found is left exactly as it is, with a line
saying so, and nothing is replaced, upgraded or deleted. Caddy is also skipped when
another web server (nginx, Apache, a container) holds ports 80/443. Use
`--tools=none` if you want no package installed at all.

**Upgrading** is the same command. It replaces the agent and console and restarts only
the `deployhelper-agent` service: no packages, no swap, no change to your apps, services,
databases or Caddyfile, and whatever was started from the console keeps running. If the
new version doesn't come up, the previous one is put back. A public console stays public
(`--no-public` closes it).

### Giving the console its own domain

```bash
curl -fsSL https://deployhelper.haneesh.site/install.sh | sudo bash -s -- --domain=devops.example.com --password
```

Leave `--domain` out and the installer asks for one when you run it in a terminal
(press Enter to skip; `--no-domain` never asks). With a domain it:

1. prints the DNS record to add, with this server's IP: an `A` record named
   `devops` (or `@` for a bare domain) pointing at the IP. You can add it while the
   install runs; on Cloudflare use "DNS only" (grey cloud) until the certificate is
   issued;
2. reuses your Caddy, or installs one if the server has none and ports 80/443 are
   free. If another web server holds them, nothing is installed and you get an nginx
   server block to paste instead;
3. at the end checks that the name points at the server (in a terminal it waits for
   you to add the record), then adds one site to the Caddyfile next to your own, which
   are not touched. Caddy validates it first and the old file is kept if it refuses;
4. serves the console at `https://devops.example.com` with an automatic certificate.

Opening that address shows the password prompt and nothing else. The console keeps
listening on `127.0.0.1` only (a domain makes `--public` unnecessary) and a password
is required whenever a domain is given. Change or remove the domain later from the
System page ("Console domain"), or with `sudo deployhelperd domain set|clear|show`.
The webhook domain on the same page forwards only `/webhooks/*`; everything else on
it answers 404.

The console has a root terminal, so it is protected by **one owner password**,
stored hashed in the agent's own SQLite (no Postgres needed). Set it while
installing, or choose it on your first visit:

```bash
# ask for it (typed twice, not echoed)
curl -fsSL https://deployhelper.haneesh.site/install.sh | sudo bash -s -- --password
# or give it inline (it will be in your shell history)
curl -fsSL https://deployhelper.haneesh.site/install.sh | sudo bash -s -- --password='a long passphrase'
```

By default the panel listens on `127.0.0.1:8099` only and the installer prints the
SSH command to reach it:

```bash
ssh -L 8099:127.0.0.1:8099 you@your-server   # then open http://localhost:8099
```

Options go after `bash -s --`: `--password[=PASSWORD]` to set the console
password now, `--domain=NAME` (above), `--tools=git,caddy` (or `none`) to choose extras, `--public` to
also listen on every interface (the password is then all that stands between the
internet and a root shell, so make it long and put the console behind HTTPS),
`--no-swap`, and `--uninstall` to remove the agent while keeping
`/var/lib/deployhelper`, `/srv/deployhelper/apps` and `/etc/deployhelper`.
Running it again upgrades in place.

**The password.** It is never written to the agent's settings file; the
installer hands it to `deployhelperd passwd`, which stores only a bcrypt hash.
Forgot it, or want to change it from the server? Run it there:

```bash
sudo deployhelperd passwd            # asks twice, nothing echoed
echo 'new passphrase' | sudo deployhelperd passwd --stdin
```

(`passwd` and `domain` read `/etc/deployhelper/agent.env`, so they find the agent's
real data folder wherever you run them.)

Doing so signs every browser out. You can also change it from the console
(sidebar, "Change password"). If no password exists yet and the panel is open to
the network, the first-visit screen asks for a one-time setup code that the agent
prints in its log and keeps in `<data>/setup-code`, so a stranger who finds the
port first can't claim it. On loopback no code is needed.

`DEPLOYHELPER_AUTH` picks the login: `password` (the default when there is no
`DATABASE_URL`), `off` (no login; loopback only), or leave it unset with
`DATABASE_URL` set for Postgres accounts.

## Managing what is already on the server

deployhelper doesn't only manage what it created. Several pages read the server as
it is:

- **Auto-deploy** replaces a hand-made CI webhook server. It finds every frontend and backend
  that is a git checkout (frontends from the Caddyfile; backends from the service behind each
  proxied site, using the service's working folder), lets you pick which to set up, and
  creates them all in one step. Each gets a webhook URL and a secret to paste into its GitHub
  repository (Settings → Webhooks, content type `application/json`, *Just the push event*).
  On a push to the tracked branch deployhelper checks the secret, pulls the latest code, runs
  the install command (and the database schema step, for Prisma projects, if you keep it
  ticked), then restarts the service (a backend) or runs the build and checks `index.html`
  (a frontend). A backend keeps its own systemd unit: deployhelper restarts it by name, checks
  it came back and fails the deploy with the journal if it didn't; it never writes, replaces or
  deletes that unit. Anything else GitHub sends is ignored: other branches, deleted branches,
  issues, stars. Every call is kept in a per-app delivery log (the app page, "Recent
  deliveries") so "GitHub says delivered but nothing happened" can be explained. The address
  GitHub calls is the webhook domain if you set one (best: it forwards only `/webhooks/*`),
  otherwise the console domain. Git access for these projects defaults to **the git access already
  on the server**: the deploy runs as the user who owns the project's folder, so it uses that
  user's SSH key and stored credentials, exactly as a `git pull` by hand does, and nothing new
  is needed on GitHub. (If only root had working credentials, choose a deploy key on the app's
  page instead.)
- **Backends & services** lists every systemd service (your backend apps live here; yours, deployhelper's and the
  distro's) with its state and whether it starts at boot. Pick one to start,
  stop, restart, reload, enable or disable it, read its unit file and follow its
  live log. Tabs separate the services someone wrote by hand from the ones
  packages ship. `ssh`, `dbus`, the network manager and the agent itself can't be
  stopped, restarted or disabled from here, so you can't lock yourself out.
- **Caddy** reads the real Caddyfile, hand-written sites included. Each site
  shows its addresses and what it does (proxy, static files, redirect), and which
  app it belongs to. Hand-written sites can be edited, removed or added, or you
  can edit the whole file. Every change goes through the same safety net as
  publishing: `caddy validate`, a backup (restorable from the Backups button), and
  an automatic rollback if the reload fails. Sites deployhelper wrote for its own
  apps are shown read-only; they're regenerated from each app's Publish settings.
- **Sites & apps** reads the Caddyfile and shows what is behind every site. For a
  frontend (a site that serves files) it finds the build folder, the project it
  came from, what it is built with (React with Vite, Create React App, Next.js, Vue,
  plain HTML, ...), and the git repository behind it: the GitHub page, branch,
  commit and when it was last updated on this server. For a backend (a proxy to a
  port) it finds the program listening there and the systemd service that runs it,
  and flags a proxy to a port nothing listens on. This is read from the files
  (`.git/config`, `HEAD`, `package.json`); git itself is never run, because running
  git as root inside a folder somebody else owns can let that folder's own config run
  commands. A token pasted into a remote URL is removed before anything is shown.
  Each frontend that is a git checkout has a **Deploy from deployhelper** button.
  It opens the New app form filled in from what was found (name, GitHub repo,
  branch, the project folder, the build folder, and install/build commands taken from
  the project's lockfile, with an nvm line when Node lives only in the owner's nvm).
  The site stays where it is and keeps being served by your Caddyfile. A deploy then
  pulls the latest code from GitHub into that folder and runs the commands, and
  makes sure the served `index.html` exists afterwards. It replaces the files git
  tracks with GitHub's version, so hand edits on the server are overwritten, but it
  never deletes untracked files (`.env`, `node_modules`, uploads) and never runs
  `git clean`. The checkout keeps its own git remote, so a private repo that works
  today keeps working. The deploy runs as the folder's owner, not as root, so your own
  `git pull` and builds still work, and nothing in that folder can run commands as
  root. Pushes can deploy it
  automatically through the app's webhook. Below the found sites are the apps
  deployhelper deploys.
- **Databases** has a "Found on this server" panel: which of PostgreSQL,
  MySQL/MariaDB, Redis and MongoDB are installed or running, their port and
  whether they're open to the internet, and the SQLite files in your app folders
  (only real SQLite files are listed, and their contents are never read).
  PostgreSQL can then be managed in the console; the others link to their service.
- **Apps folder:** the System page sets where new apps are checked out by default
  (`/srv/deployhelper/apps` at install), and the New app form has a folder picker
  to put one app anywhere. Apps keep the folder they were created with; deleting
  an app only ever removes a folder deployhelper itself created.

Changes to the Caddyfile and to services need root. On a server the agent is
root; elsewhere the console asks for your sudo password for that one action.

## Releasing

`npm run ship` builds the console and the agent for linux/amd64 and arm64
(`scripts/release.sh`, output in `site/public/dl`), builds the static site, and
deploys it to Cloudflare as `deployhelper-site` on `deployhelper.haneesh.site`
(`site/wrangler.jsonc`). The installer, the release tarballs and the landing page
are all served from that one site. `npm run release` builds the files without
deploying. Setting `DEPLOYHELPER_AUTH=off` switches the login off, which also makes
the agent refuse a non-loopback address and reject requests whose Host isn't
localhost (blocking DNS rebinding).

## Status

Early scaffold. Working: publishing apps through Caddy with DNS and health checks, env vars, a Postgres manager, custom tools and an in-browser terminal, sign-in/register with Postgres-backed sessions, system tool detection/install, app registration,
git-based deploys with live log streaming, systemd unit generation,
Caddy domain linking, GitHub webhook receiver with HMAC verification,
deploy history. Not yet built: provisioning app databases from the UI,
firewall/port management UI, roles/invites, password reset, SSH
key/deploy-key generation flow.

## License

[MIT](LICENSE)
