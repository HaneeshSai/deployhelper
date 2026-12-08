import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { api, projects as projectsApi } from '../api'
import type { App, Project, ProjectPart } from '../types'
import PartIcon from '../components/PartIcon'

export function partState(p: ProjectPart, project: Project): { label: string; tone: 'ok' | 'error' | 'missing' | 'busy' | 'warn' } {
  if (project.deploying) return { label: 'deploying', tone: 'busy' }
  if (p.kind === 'backend') {
    if (!p.installed) return { label: project.lastDeploy?.status === 'failed' ? 'not started' : 'not deployed', tone: project.lastDeploy?.status === 'failed' ? 'error' : 'missing' }
    if (p.status === 'active') return { label: 'running', tone: 'ok' }
    if (p.status === 'failed') return { label: 'crashed', tone: 'error' }
    return { label: p.status || 'stopped', tone: 'warn' }
  }
  const last = project.lastDeploy?.status
  if (!last) return { label: 'not deployed', tone: 'missing' }
  if (last === 'success') return { label: p.kind === 'frontend' ? (p.site.mode ? 'live' : 'built') : 'built', tone: 'ok' }
  // A project deploy stops at the first failing step, so a failed deploy says nothing about
  // this part itself: it just wasn't updated.
  return { label: 'not updated', tone: 'warn' }
}

export function projectState(p: Project): { label: string; tone: string } {
  if (p.deploying) return { label: 'Deploying', tone: 'busy' }
  if (!p.lastDeploy) return { label: 'Not deployed yet', tone: 'missing' }
  if (p.lastDeploy.status === 'failed') return { label: 'Last deploy failed', tone: 'error' }
  if (p.parts.some((x) => x.kind === 'backend' && x.installed && x.status === 'failed')) return { label: 'A backend crashed', tone: 'error' }
  return { label: 'Live', tone: 'ok' }
}

const shortRepo = (u: string) => u.replace(/^https?:\/\//, '').replace(/^git@/, '').replace(/\.git$/, '').replace(':', '/')

export default function Projects() {
  const [list, setList] = useState<Project[] | null>(null)
  const [apps, setApps] = useState<App[]>([])
  const [error, setError] = useState('')

  useEffect(() => {
    const load = () => {
      projectsApi.list().then(setList).catch((e: Error) => setError(e.message))
      api.listApps().then((a) => setApps(a.filter((x) => !x.projectId))).catch(() => {})
    }
    load()
    const t = setInterval(load, 8000)
    return () => clearInterval(t)
  }, [])

  return (
    <div>
      <div className="page-head">
        <div>
          <h1>Projects</h1>
          <p className="muted">Each project is one repository: its frontends and backends deploy together.</p>
        </div>
        <div className="page-actions">
          <Link to="/projects/new">
            <button>+ New project</button>
          </Link>
        </div>
      </div>
      {error && <p className="error">{error}</p>}

      {list && list.length === 0 && (
        <div className="empty">
          <h3>Deploy your first project</h3>
          <p className="muted">
            Paste a repository address. deployhelper finds the frontend and backend folders in it, builds them, runs the backends
            and puts them on your domains.
          </p>
          <Link to="/projects/new">
            <button className="big">+ New project</button>
          </Link>
        </div>
      )}

      <div className="app-grid">
        {list?.map((p) => {
          const st = projectState(p)
          const domains = p.parts.flatMap((x) => x.site.domains ?? [])
          return (
            <Link key={p.id} to={`/projects/${p.id}`} className="app-card project-card">
              <div className="top">
                <div style={{ minWidth: 0 }}>
                  <h3>{p.name}</h3>
                  <div className="repo">
                    {shortRepo(p.repoUrl)} · {p.branch}
                  </div>
                </div>
                <span className={`badge badge-${st.tone}`}>{st.label}</span>
              </div>
              <div className="chips">
                {p.parts.map((x) => {
                  const s = partState(x, p)
                  return (
                    <span className="chip" key={x.id} title={`${x.subdir} · ${s.label}`}>
                      <span className={`dot dot-${s.tone === 'ok' ? 'ok' : s.tone === 'error' ? 'fail' : 'idle'}`} />
                      {x.subdir === '.' ? x.kind : x.subdir}
                    </span>
                  )
                })}
              </div>
              {domains.length > 0 && <div className="muted" style={{ fontSize: 12.5 }}>{domains.slice(0, 3).join(' · ')}{domains.length > 3 ? ` +${domains.length - 3}` : ''}</div>}
            </Link>
          )
        })}
      </div>

      {apps.length > 0 && (
        <>
          <div className="row-between" style={{ marginTop: 40 }}>
            <h2 style={{ margin: 0 }}>Single apps</h2>
            <Link to="/apps/new">
              <button className="ghost">+ Single app</button>
            </Link>
          </div>
          <p className="muted">Apps deployed on their own, one repository each, and sites that were already on this server.</p>
          <div className="app-grid">
            {apps.map((a) => (
              <Link key={a.id} to={`/apps/${a.id}`} className="app-card" style={{ display: 'flex', gap: 12 }}>
                <PartIcon kind={a.runtime === 'static' || !a.startCmd ? 'frontend' : 'backend'} />
                <div style={{ minWidth: 0 }}>
                  <h3 style={{ fontSize: 15 }}>{a.name}</h3>
                  <p className="muted" style={{ fontSize: 12.5 }}>{a.domain || shortRepo(a.repoUrl)}</p>
                </div>
              </Link>
            ))}
          </div>
        </>
      )}
    </div>
  )
}
