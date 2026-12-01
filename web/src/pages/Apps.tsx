import { useCallback, useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { api, sites as sitesApi } from '../api'
import type { App, DiscoveredSite, SiteProject, SiteUpstream, SitesScan } from '../types'
import { useSudo } from '../components/useSudo'

function when(iso: string): string {
  if (!iso) return '—'
  const d = new Date(iso)
  return Number.isNaN(d.getTime()) ? '—' : d.toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' })
}

function shortRepo(url: string): string {
  return url.replace(/^https?:\/\//, '')
}

function siteUrl(addr: string): string | null {
  if (addr.startsWith(':') || addr.includes('*') || addr.includes('{')) return null
  return /^https?:\/\//.test(addr) ? addr : `https://${addr}`
}

// adoptLink opens the New app form filled in from what was found, so an existing
// site becomes an app deployhelper deploys in one step.
function adoptLink(site: DiscoveredSite, p: SiteProject): string {
  const first = (site.addresses[0] ?? 'site').toLowerCase().replace(/^https?:\/\//, '').replace(/^www\./, '')
  const name = first.replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 40) || 'site'
  const q = new URLSearchParams({
    adopt: '1',
    name,
    repo: p.repoUrl,
    branch: p.branch || 'main',
    workdir: p.projectDir,
    buildDir: p.buildDir,
    install: [p.nodeSetup, p.installCmd].filter(Boolean).join('\n'),
    build: p.buildCmd,
  })
  return `/apps/new?${q}`
}

function Address({ site }: { site: DiscoveredSite }) {
  return (
    <>
      {site.addresses.map((a) => {
        const url = siteUrl(a)
        return (
          <div key={a}>
            {url ? (
              <a className="link" href={url} target="_blank" rel="noreferrer">
                {a}
              </a>
            ) : (
              a
            )}
          </div>
        )
      })}
    </>
  )
}

function ProjectDetails({ p }: { p: SiteProject }) {
  return (
    <table className="kv">
      <tbody>
        <tr>
          <th>Built with</th>
          <td>
            <span className="tag">{p.framework}</span>
            {p.packageName && <span className="muted"> {p.packageName}</span>}
          </td>
        </tr>
        <tr>
          <th>GitHub</th>
          <td>
            {p.repoWebUrl ? (
              <a className="link" href={p.repoWebUrl} target="_blank" rel="noreferrer">
                {shortRepo(p.repoWebUrl)}
              </a>
            ) : p.repoUrl ? (
              <code>{p.repoUrl}</code>
            ) : (
              <span className="muted">not linked to a git repository</span>
            )}
            {p.branch && <span className="muted"> · branch <code>{p.branch}</code></span>}
            {p.commit && <span className="muted"> · <code>{p.commit.slice(0, 7)}</code></span>}
          </td>
        </tr>
        {p.updatedAt && (
          <tr>
            <th>Last updated here</th>
            <td>
              {when(p.updatedAt)}
              {p.updatedBy && <span className="muted"> ({p.updatedBy})</span>}
            </td>
          </tr>
        )}
        <tr>
          <th>Build folder</th>
          <td>
            <code>{p.buildDir}</code>
            {!p.buildExists && <span className="badge badge-error">missing</span>}
            {p.buildExists && p.builtAt && <span className="muted"> · built {when(p.builtAt)}</span>}
          </td>
        </tr>
        {p.projectDir && (
          <tr>
            <th>Project folder</th>
            <td>
              <code>{p.projectDir}</code>
              {p.outputDir && p.outputDir !== '.' && <span className="muted"> · output <code>{p.outputDir}</code></span>}
            </td>
          </tr>
        )}
        {p.buildCmd && (
          <tr>
            <th>Build command</th>
            <td><code>{p.buildCmd}</code></td>
          </tr>
        )}
      </tbody>
    </table>
  )
}

function Upstream({ u }: { u: SiteUpstream }) {
  return (
    <div>
      <code>{u.target}</code>
      {u.local && u.found ? (
        <>
          {' '}→{' '}
          {u.unit ? (
            <Link className="link" to={`/services?unit=${encodeURIComponent(u.unit)}`}>{u.unit.replace(/\.service$/, '')}</Link>
          ) : u.docker ? (
            <span className="tag">Docker container</span>
          ) : u.userUnit ? (
            <span className="muted" title="A service of a user's own systemd manager; manage it with systemctl --user">
              {u.userUnit.replace(/\.service$/, '')} <span className="tag">user service</span>
            </span>
          ) : (
            <span className="muted">{u.process || 'a program'} (not a service)</span>
          )}
          {u.public && <span className="badge badge-error" title="reachable from outside, not only through Caddy">port open to the internet</span>}
        </>
      ) : u.local ? (
        <span className="badge badge-error" title="Caddy forwards here, but nothing is listening">nothing listening</span>
      ) : (
        <span className="muted"> (another machine)</span>
      )}
    </div>
  )
}

export default function Apps() {
  const [apps, setApps] = useState<App[]>([])
  const [loading, setLoading] = useState(true)
  const [scan, setScan] = useState<SitesScan | null>(null)
  const { act, error, prompt } = useSudo()

  const load = useCallback(() => {
    void act('Read the Caddyfile', async (pw) => {
      setScan(await sitesApi.scan(pw))
    })
  }, [act])

  useEffect(() => {
    api.listApps().then((a) => setApps(a ?? [])).finally(() => setLoading(false))
    load()
  }, [load])

  const found = scan?.sites ?? []
  const frontends = found.filter((s) => s.kind === 'frontend' || s.kind === 'frontend+backend')
  const backends = found.filter((s) => s.kind === 'backend' || s.kind === 'frontend+backend')
  const others = found.filter((s) => s.kind === 'redirect' || s.kind === 'other')

  return (
    <div>
      <div className="row-between">
        <h1>Sites &amp; apps</h1>
        <div className="button-row" style={{ margin: 0 }}>
          <Link to="/auto-deploy"><button>Set up auto-deploy</button></Link>
          <button className="ghost" onClick={load}>Rescan</button>
        </div>
      </div>
      <p className="muted">
        Everything Caddy serves on this server. <strong>Sites</strong> are found by reading the Caddyfile: for frontends, the
        build folder and the GitHub repo behind it; for backends, the service that runs them (manage those on the{' '}
        <Link className="link" to="/services">Backends &amp; services</Link> page). <strong>Apps</strong> are projects deployhelper itself
        deploys from git.
      </p>
      {error && <p className="error">{error}</p>}

      {!scan ? (
        <p className="muted">reading the Caddyfile…</p>
      ) : !scan.exists ? (
        <p className="callout">There's no Caddyfile at <code>{scan.path}</code>, so no sites to show.</p>
      ) : (
        <>
          <h2>Frontends ({frontends.length})</h2>
          {frontends.length === 0 ? (
            <p className="muted">No site in the Caddyfile serves static files.</p>
          ) : (
            <div className="site-grid">
              {frontends.map((s) => (
                <div className="panel" key={s.addresses.join(',')}>
                  <div className="row-between">
                    <div className="site-title"><Address site={s} /></div>
                    <div>
                      {s.projects[0] && <span className="tag">{s.projects[0].framework}</span>}
                      {(s.managed || s.app) && <span className="tag">deployed here</span>}
                    </div>
                  </div>
                  {s.app && s.appId && (
                    <p className="muted">
                      deployhelper deploys this one: <Link className="link" to={`/apps/${s.appId}`}>{s.app}</Link>
                    </p>
                  )}
                  {s.projects.map((p) => (
                    <div key={p.buildDir}>
                      <ProjectDetails p={p} />
                      {p.notes.map((n) => (
                        <p className="muted" key={n}>⚠ {n}</p>
                      ))}
                      {!s.managed && !s.app && p.isGit && p.repoUrl && p.projectDir && (
                        <div className="button-row" style={{ margin: '4px 0 0' }}>
                          <Link to={adoptLink(s, p)}>
                            <button title="Let deployhelper pull the latest code from GitHub and rebuild this site. It stays served by your Caddyfile.">
                              Deploy from deployhelper
                            </button>
                          </Link>
                        </div>
                      )}
                    </div>
                  ))}
                  {s.upstreams.length > 0 && (
                    <>
                      <h4>Also proxies to a backend</h4>
                      {s.upstreams.map((u) => <Upstream u={u} key={u.target} />)}
                    </>
                  )}
                </div>
              ))}
            </div>
          )}

          <h2>Backends ({backends.length})</h2>
          {backends.length === 0 ? (
            <p className="muted">No site in the Caddyfile proxies to a backend.</p>
          ) : (
            <table className="tool-table">
              <thead>
                <tr><th>Address</th><th>Forwards to</th><th></th></tr>
              </thead>
              <tbody>
                {backends.map((s) => (
                  <tr key={s.addresses.join(',')}>
                    <td><Address site={s} /></td>
                    <td>{s.upstreams.map((u) => <Upstream u={u} key={u.target} />)}</td>
                    <td className="actions">
                      {s.app && s.appId ? <Link className="link" to={`/apps/${s.appId}`}>{s.app}</Link> : null}
                      {s.managed && <span className="tag">deployed here</span>}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
          {others.length > 0 && (
            <p className="muted">
              Also in the Caddyfile: {others.map((s) => s.addresses.join(', ')).join(' · ')} (redirects and other sites; see the{' '}
              <Link className="link" to="/caddy">Caddy</Link> page).
            </p>
          )}
        </>
      )}

      <div className="row-between" style={{ marginTop: 28 }}>
        <h2 style={{ margin: 0 }}>Deployed by deployhelper</h2>
        <Link to="/apps/new">
          <button>+ New app</button>
        </Link>
      </div>
      {loading ? (
        <p>loading…</p>
      ) : apps.length === 0 ? (
        <p className="muted">
          Nothing deployed from here yet. Add one to have deployhelper pull a repo, build it, restart it and publish it on a domain.
        </p>
      ) : (
        <div className="app-grid">
          {apps.map((a) => (
            <Link to={`/apps/${a.id}`} key={a.id} className="app-card">
              <h3>{a.name}{a.adoption && <span className="tag">existing site</span>}</h3>
              <p className="muted">{a.repoUrl}</p>
              <p className="muted">
                {a.runtime || 'unspecified'} · port {a.port || '—'} {a.domain && `· ${a.domain}`}
              </p>
            </Link>
          ))}
        </div>
      )}
      {prompt}
    </div>
  )
}
