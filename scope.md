# Scope

Everything not built yet. What exists is in [progress.md](progress.md).
Items are grouped by area; the "Next up" list is the suggested order.

## Next up (suggested order)

1. Attach a database to an app (inject its connection string as an env var).
2. Deploy lock, health-check gate and rollback.
3. HTTPS for the panel itself, for remote access without an SSH tunnel (webhooks no longer need this — see the webhook domain in progress.md).
4. Real-server dry runs on every supported distro.
5. Turn an existing service or hand-written Caddy site into a full deployhelper app (deploys, env, webhook).
6. Manage MySQL/MariaDB, Redis and MongoDB like PostgreSQL (today they are only discovered).

## Deploy loop

- Edit the repository URL and the app's folder (branch, commands and port are editable now; the URL has its own access panel).
- Writing the systemd unit still needs the agent to be root. Off a server it should ask for the sudo password.
- Attach a database to an app and inject the connection string into its env.
- Deploy lock so two deploys of the same app can't overlap.
- Rollback to a previous release.
- Health-check gate: only switch over if the new version answers.
- Zero-downtime deploys (start the new build, then swap).
- Failure notifications (email, Slack, Discord, generic webhook).
- GitLab and Bitbucket webhook signatures (GitHub's HMAC only, so far).
- The webhook domain currently needs a plain manual A record, same as an app; no automation.
- Adopt an existing systemd service (a backend) as an app. Hand-written frontend sites can be adopted from the Sites page; backends are listed but not yet deployable from here.
- Order deploy history by row id (timestamps are second-resolution).
- Build on push to other branches (preview deploys).
- Cron jobs and background workers as first-class app types.

## Security and access

- Owner password: rate-limit and lockout tuning, 2FA, and a "forgot password" that doesn't need shell access.
- HTTPS for the panel: Caddy on a name that needs no domain (sslip.io) or a Cloudflare quick tunnel.
- Trusted-proxy handling for rate limits behind a reverse proxy.
- Run apps as per-app unprivileged Linux users. Everything currently runs as root.
- Restore accounts when wanted: roles and invites, password reset and change, profile page, email sending, 2FA.
- Restore `site/app/_auth` and drop the `AUTH=off` default in `scripts/install.sh` when accounts return.
- Audit log page (entries are written but there is no page to see them).
- The marketing opt-in is stored but unused.
- Privacy policy and terms pages.
- Secret encryption at rest (tokens and env values are stored in plain SQLite and files with restrictive permissions).

## Installer and small servers

- Skip or defer PostgreSQL by default on tiny servers, plus a low-memory warning in the console.
- Dry runs on real Ubuntu, Debian, Fedora, Rocky and Arch servers (only Ubuntu has run for real).
- CI matrix that runs the installer in containers for each distro.
- Self-update button in the console.
- Release hosting beyond the Cloudflare site (for example GitHub Releases as a mirror).
- Unattended security upgrades and other OS hygiene options.
- Other init systems and non-systemd hosts (currently systemd only).

## Observability

- Persist metrics history (currently one hour, in memory, lost on restart).
- Alerts: service down, deploy failed, disk nearly full, memory pressure.
- Per-app metrics history and request/error counts.
- Uptime checks against each published domain.

## Databases

- Row editing and CSV export/import.
- Query history and saved queries.
- Dump, restore and scheduled backups, with an off-server destination (S3-compatible).
- Roles and grants UI.
- Backup of the agent's own SQLite state.
- Other engines (MySQL/MariaDB, Redis).

## Firewall

- Source-limited rules (allow from one IP or range) and named services. Rules are plain allow-from-anywhere ports today.
- Fail2ban-style protection for SSH.

## Domains and DNS

- Cloudflare DNS automation using a "Zone, DNS, Edit" API token (offered, awaiting a decision). The current login can't edit DNS.
- Other DNS providers.
- Redirect rules, basic auth, and custom headers per site.
- Wildcard certificates.

## Site and docs

- Real console screenshot on the landing page.
- Docs pages and a pricing page.
- Public roadmap and changelog.
- Comparison page against Coolify and similar tools.

## Product and business

- Multi-server: one console managing several VPSes.
- Team features (shared access, per-app permissions) once accounts return.
- Decide on pricing and licensing (open core, hosted control plane, or support).
- Portfolio material: demo video, walkthrough, architecture write-up.

## Housekeeping

- Push to GitHub: the repo has no commits and nothing has been pushed.
- README "Status" section is out of date (it still lists shipped features as not built).
- Console and site tests (there are none).
- CI workflow: none yet (`.github` doesn't exist). Plan: on every push run `go vet` and `go test ./...`, the console `tsc` and build, the site build, and `bash scripts/install_test.sh`. Needs the repo on GitHub first.
- Accessibility and mobile pass on the console.
