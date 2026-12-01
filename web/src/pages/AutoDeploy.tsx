import { useCallback, useEffect, useMemo, useState } from 'react'
import { Link } from 'react-router-dom'
import { api, sites as sitesApi } from '../api'
import type { AccessMethod, AdoptItem, AdoptResult, DiscoveredSite, SiteProject, SitesScan, WebhookBase } from '../types'
import CopyField from '../components/CopyField'
import { useSudo } from '../components/useSudo'

type Candidate = {
  key: string
  kind: 'frontend' | 'backend'
  where: string // the domain, or the service
  name: string
  repoUrl: string
  repoWebUrl: string
  branch: string
  workdir: string
  buildDir?: string
  serviceUnit?: string
  framework: string
  installLines: string
  buildCmd: string
  startCmd?: string
  port?: number
  prisma: boolean
  selected: boolean
  runPrisma: boolean
  note: string
}

const slug = (s: string) => s.toLowerCase().replace(/^https?:\/\//, '').replace(/^www\./, '').replace(/\.service$/, '').replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 36) || 'app'

// A deploy installs with what the project already uses; `npm ci` is strict about the lockfile, so
// for npm the forgiving `npm install` is used (it is what a hand-made script typically ran).
function installFor(p: SiteProject): string {
  const cmd = p.installCmd === 'npm ci' ? 'npm install' : p.installCmd
  return [p.nodeSetup, cmd].filter(Boolean).join('\n')
}

function candidatesFrom(scan: SitesScan): Candidate[] {
  const out: Candidate[] = []
  const seenDirs = new Set<string>()
  const used = new Set<string>()
  const unique = (base: string) => {
    let n = base
    for (let i = 2; used.has(n); i++) n = `${base.slice(0, 36)}-${i}`
    used.add(n)
    return n
  }
  const ok = (p?: SiteProject) => !!p && p.isGit && !!p.repoUrl && !!p.projectDir && !seenDirs.has(p.projectDir)

  scan.sites.forEach((s: DiscoveredSite) => {
    if (s.managed || s.app) return
    // frontends: sites that serve files
    for (const p of s.projects) {
      if (!ok(p)) continue
      seenDirs.add(p.projectDir)
      out.push({
        key: `f:${p.buildDir}`, kind: 'frontend', where: s.addresses[0] ?? p.buildDir, name: unique(slug(s.addresses[0] ?? p.buildDir)),
        repoUrl: p.repoUrl, repoWebUrl: p.repoWebUrl, branch: p.branch || 'main', workdir: p.projectDir, buildDir: p.buildDir,
        framework: p.framework, installLines: p.installCmd ? installFor(p) : '', buildCmd: p.buildCmd, prisma: false,
        selected: true, runPrisma: false, note: p.buildExists ? '' : 'the build folder is missing right now',
      })
    }
    // backends: proxies whose service lives in a git checkout
    for (const u of s.upstreams) {
      const p = u.project
      if (!u.service || !p || u.app || !ok(p)) continue
      seenDirs.add(p.projectDir)
      const exec = u.service.execStart
      const builds = !!p.buildCmd && /\b(dist|build|lib)\//.test(exec)
      out.push({
        key: `b:${u.service.unit}`, kind: 'backend', where: u.service.unit, name: unique(slug(u.service.unit)),
        repoUrl: p.repoUrl, repoWebUrl: p.repoWebUrl, branch: p.branch || 'main', workdir: p.projectDir, serviceUnit: u.service.unit,
        framework: p.framework, installLines: p.installCmd ? installFor(p) : '', buildCmd: builds ? p.buildCmd : '',
        startCmd: exec, port: u.port, prisma: p.prisma, selected: true, runPrisma: p.prisma,
        note: u.public ? 'its port is open to the internet' : '',
      })
    }
  })
  return out
}

const GITHUB = 'https://github.com'
const hooksUrl = (c: { repoWebUrl: string }) => (c.repoWebUrl.startsWith(GITHUB) ? `${c.repoWebUrl}/settings/hooks/new` : c.repoWebUrl)

export default function AutoDeploy() {
  const [scan, setScan] = useState<SitesScan | null>(null)
  const [base, setBase] = useState<WebhookBase | null>(null)
  const [cands, setCands] = useState<Candidate[]>([])
  const [access, setAccess] = useState<AccessMethod>('system')
  const [creating, setCreating] = useState(false)
  const [results, setResults] = useState<AdoptResult[] | null>(null)
  const [createError, setCreateError] = useState('')
  const { act, error, prompt } = useSudo()

  const load = useCallback(() => {
    setResults(null)
    api.webhookBase().then(setBase).catch(() => {})
    void act('Read the Caddyfile', async (pw) => {
      const s = await sitesApi.scan(pw)
      setScan(s)
      setCands(candidatesFrom(s))
    })
  }, [act])
  useEffect(load, [load])

  const patch = (key: string, p: Partial<Candidate>) => setCands((cs) => cs.map((c) => (c.key === key ? { ...c, ...p } : c)))
  const chosen = useMemo(() => cands.filter((c) => c.selected), [cands])
  const kindOf = (name: string) => cands.find((c) => c.name === name)?.kind

  async function create() {
    setCreating(true)
    setCreateError('')
    try {
      const items: AdoptItem[] = chosen.map((c) => ({
        name: c.name,
        repoUrl: c.repoUrl,
        branch: c.branch,
        runtime: c.kind === 'frontend' ? 'static' : 'node',
        workdir: c.workdir,
        installCmd: [c.installLines, c.runPrisma ? 'npx prisma db push' : ''].filter(Boolean).join('\n'),
        buildCmd: c.buildCmd,
        startCmd: c.startCmd,
        port: c.port,
        accessMethod: access,
        buildDir: c.buildDir,
        serviceUnit: c.serviceUnit,
      }))
      setResults((await api.adoptMany(items)).results)
    } catch (err) {
      setCreateError((err as Error).message)
    } finally {
      setCreating(false)
    }
  }

  const baseUrl = base?.url ?? ''
  const payloadUrl = (id: string) => (baseUrl ? `${baseUrl}/webhooks/${id}` : `https://<set a webhook domain>/webhooks/${id}`)

  // ---- after creating ----
  if (results) {
    const made = results.filter((r) => r.ok && r.app)
    const failed = results.filter((r) => !r.ok)
    const asText = made
      .map((r) => `${r.name}\n  Payload URL: ${payloadUrl(r.app!.id)}\n  Content type: application/json\n  Secret: ${r.app!.webhookSecret}\n  Events: just the push event`)
      .join('\n\n')
    return (
      <div>
        <h1>Auto-deploy: {made.length} ready</h1>
        {!baseUrl && (
          <p className="callout">
            GitHub can't reach the console yet. Give this server a public address for webhooks first: set a <strong>Webhook domain</strong> (or a
            Console domain) on the <Link to="/">System page</Link>, then come back to this list; the addresses below will fill in.
          </p>
        )}
        <p className="muted">
          For each project, add a webhook in its GitHub repository: <strong>Settings → Webhooks → Add webhook</strong>, then fill in the three
          values below. Choose <strong>Just the push event</strong>. GitHub sends a test call straight away; the app's page shows it under
          “Recent deliveries”.
        </p>
        <div className="button-row">
          <button onClick={() => navigator.clipboard?.writeText(asText)} disabled={!baseUrl}>Copy everything as text</button>
          <Link to="/apps"><button className="ghost">Back to Sites &amp; apps</button></Link>
        </div>
        {made.map((r) => (
          <div className="panel" key={r.app!.id}>
            <div className="row-between">
              <h3 style={{ margin: 0 }}>
                <Link className="link" to={`/apps/${r.app!.id}`}>{r.name}</Link>
              </h3>
              <span className="tag">{kindOf(r.name) === 'backend' ? 'backend: restarts its service' : 'frontend: rebuilds'}</span>
            </div>
            <CopyField label="Payload URL" value={payloadUrl(r.app!.id)} />
            <CopyField label="Secret" value={r.app!.webhookSecret ?? ''} />
            <p className="muted" style={{ marginBottom: 0 }}>
              Content type <code>application/json</code>
              {r.app!.repoUrl && (
                <>
                  {' · '}
                  <a className="link" href={hooksUrl({ repoWebUrl: cands.find((c) => c.name === r.name)?.repoWebUrl ?? '' })} target="_blank" rel="noreferrer">
                    open this repo's webhooks page ↗
                  </a>
                </>
              )}
            </p>
          </div>
        ))}
        {failed.length > 0 && (
          <>
            <h2>Not set up</h2>
            <table className="tool-table">
              <tbody>
                {failed.map((r) => (
                  <tr key={r.name}><td><strong>{r.name}</strong></td><td className="error">{r.error}</td></tr>
                ))}
              </tbody>
            </table>
          </>
        )}
        <h2>Then</h2>
        <p className="muted">
          Once a push deploys correctly, remove the old webhook from that repository and retire the old CI server. A push to the tracked branch
          pulls the latest code, installs, and then restarts the service (backends) or rebuilds (frontends). Anything else GitHub sends is
          ignored.
        </p>
      </div>
    )
  }

  // ---- choosing ----
  return (
    <div>
      <h1>Auto-deploy</h1>
      <p className="muted">
        Deploy on every push. For each project below, deployhelper gives you a webhook URL and a secret to paste into the GitHub repository.
        When GitHub calls it, deployhelper checks the secret, and for a push to the tracked branch it pulls the latest code, installs, and
        then <strong>restarts the service</strong> (a backend) or <strong>rebuilds the site</strong> (a frontend). Your sites stay served by
        your Caddyfile and your services keep their own systemd units.
      </p>
      {error && <p className="error">{error}</p>}
      {base && !base.url && (
        <p className="callout">
          GitHub needs a public address to call. Set a <strong>Webhook domain</strong> (best: it forwards nothing but webhooks) or a Console
          domain on the <Link to="/">System page</Link>. You can still create the apps now and fill the address in later.
        </p>
      )}
      {base?.url && (
        <p className="muted">
          GitHub will call <code>{base.url}/webhooks/…</code>{base.source === 'console-domain' ? ' (your console domain; a webhook-only domain is safer)' : ''}.
        </p>
      )}

      {!scan ? (
        <p className="muted">scanning the Caddyfile and services…</p>
      ) : cands.length === 0 ? (
        <p className="callout">
          Nothing to set up: every site and backend that is a git checkout is already deployed from here, or none was found. (Looked at {scan.sites.length}{' '}
          sites in <code>{scan.path}</code>.)
        </p>
      ) : (
        <>
          <div className="row" style={{ alignItems: 'center', flexWrap: 'wrap' }}>
            <label className="check" style={{ margin: 0 }}>
              Git access:{' '}
              <select value={access} onChange={(e) => setAccess(e.target.value as AccessMethod)}>
                <option value="system">Git access already on this server (the folder owner's SSH key / credentials)</option>
                <option value="none">Public repositories only</option>
              </select>
            </label>
            <button className="ghost" onClick={() => setCands((cs) => cs.map((c) => ({ ...c, selected: true })))}>Select all</button>
            <button className="ghost" onClick={() => setCands((cs) => cs.map((c) => ({ ...c, selected: false })))}>Select none</button>
          </div>
          <table className="tool-table">
            <thead>
              <tr><th></th><th>Name</th><th>Project</th><th>On every push</th></tr>
            </thead>
            <tbody>
              {cands.map((c) => (
                <tr key={c.key}>
                  <td><input type="checkbox" checked={c.selected} onChange={(e) => patch(c.key, { selected: e.target.checked })} /></td>
                  <td style={{ minWidth: 200 }}>
                    <input value={c.name} onChange={(e) => patch(c.key, { name: e.target.value.toLowerCase() })} pattern="[a-z0-9][a-z0-9\-]{0,39}" />
                    <div className="muted">{c.kind === 'frontend' ? 'frontend' : 'backend'} · {c.where}</div>
                  </td>
                  <td>
                    <span className="tag">{c.framework}</span>
                    <div>
                      <a className="link" href={c.repoWebUrl || '#'} target="_blank" rel="noreferrer">{(c.repoWebUrl || c.repoUrl).replace(/^https?:\/\//, '')}</a>{' '}
                      <span className="muted">· {c.branch}</span>
                    </div>
                    <div className="muted"><code>{c.workdir}</code></div>
                    {c.note && <div className="muted">⚠ {c.note}</div>}
                  </td>
                  <td>
                    <ol className="steps">
                      <li>pull <code>{c.branch}</code> from GitHub</li>
                      {c.installLines && <li>{c.installLines.split('\n').filter((l) => !l.startsWith('export ') && !l.startsWith('. ')).map((l) => <code key={l}>{l}</code>)}</li>}
                      {c.prisma && (
                        <li>
                          <label className="check" style={{ margin: 0 }}>
                            <input type="checkbox" checked={c.runPrisma} onChange={(e) => patch(c.key, { runPrisma: e.target.checked })} />
                            <code>npx prisma db push</code> <span className="muted">(updates the database schema)</span>
                          </label>
                        </li>
                      )}
                      {c.buildCmd && <li><code>{c.buildCmd}</code></li>}
                      <li>{c.kind === 'backend' ? <>restart <code>{c.serviceUnit}</code> and check it started</> : <>check <code>{c.buildDir}/index.html</code> is there</>}</li>
                    </ol>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          {createError && <p className="error">{createError}</p>}
          <div className="button-row">
            <button onClick={create} disabled={creating || chosen.length === 0}>
              {creating ? 'Creating…' : `Create ${chosen.length} auto-deploy${chosen.length === 1 ? '' : 's'}`}
            </button>
            <button className="ghost" onClick={load}>Rescan</button>
          </div>
          <p className="muted">
            Nothing is deployed by this step. It only registers the projects and creates their webhook secrets; the next screen shows what to paste
            into GitHub. Each deploy replaces files git tracks with GitHub's version and never deletes untracked files. You can change any
            command later in the app's Settings.
          </p>
        </>
      )}
      {prompt}
    </div>
  )
}
