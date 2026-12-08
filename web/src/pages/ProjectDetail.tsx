import { useCallback, useEffect, useState } from 'react'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router-dom'
import { api, ApiError, pg, projects } from '../api'
import type { DeployLog, PartInput, PgDatabase, Project, WebhookDelivery } from '../types'
import LogStream from '../components/LogStream'
import PartIcon, { KIND_LABEL } from '../components/PartIcon'
import CopyField from '../components/CopyField'
import FolderEditor, { choiceFrom, type FolderChoice } from '../components/FolderEditor'
import { toEnvMap } from '../components/EnvRows'
import SudoPrompt from '../components/SudoPrompt'
import { partState, projectState } from './Projects'

function when(iso?: string | null) {
  if (!iso) return '—'
  const d = new Date(iso.includes('T') ? iso : iso.replace(' ', 'T') + 'Z')
  return Number.isNaN(d.getTime()) ? iso : d.toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' })
}

type Tab = 'deploys' | 'auto' | 'settings'

export default function ProjectDetail() {
  const { id = '' } = useParams()
  const [q, setQ] = useSearchParams()
  const navigate = useNavigate()
  const [p, setP] = useState<Project | null>(null)
  const [logs, setLogs] = useState<DeployLog[]>([])
  const [job, setJob] = useState(q.get('job') ?? '')
  const [tab, setTab] = useState<Tab>('deploys')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [adding, setAdding] = useState<FolderChoice[] | null>(null)
  const [deleting, setDeleting] = useState(false)
  const [sudo, setSudo] = useState<{ title: string; run: (pw: string) => Promise<void> } | null>(null)

  const load = useCallback(() => {
    projects
      .get(id)
      .then((x) => {
        setP(x)
        if (x.deploying) setJob((j) => j || x.deploying)
      })
      .catch((e: Error) => setError(e.message))
    projects.logs(id).then(setLogs).catch(() => {})
  }, [id])

  useEffect(() => {
    load()
    const t = setInterval(load, 10000)
    return () => clearInterval(t)
  }, [load])

  if (!p) return error ? <p className="error">{error}</p> : <p className="muted">loading…</p>

  async function deploy() {
    setBusy(true)
    setError('')
    try {
      const r = await projects.deploy(id)
      setJob(r.jobId)
      setQ({})
      load()
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setBusy(false)
    }
  }

  async function startAdding() {
    setError('')
    try {
      const r = await projects.rescan(id)
      setAdding(r.scan.folders.map((f) => ({ ...choiceFrom(f), kind: 'skip' })))
    } catch (e) {
      setError((e as Error).message)
    }
  }

  async function saveAdded(pw?: string) {
    if (!adding) return
    const parts: PartInput[] = adding
      .filter((c) => c.kind !== 'skip')
      .map((c) => ({ path: c.folder.path, kind: c.kind, buildCmd: c.buildCmd, startCmd: c.startCmd, outputDir: c.outputDir, domain: c.domain, www: c.www, env: toEnvMap(c.env) }))
    try {
      setP(await projects.addParts(id, parts, pw))
      setAdding(null)
    } catch (e) {
      if (e instanceof ApiError && e.code === 'needs_root') setSudo({ title: 'Publish the domains', run: (x) => saveAdded(x) })
      else setError((e as Error).message)
      if (pw) throw e
    }
  }

  const st = projectState(p)
  const order = { build: 0, backend: 1, frontend: 2 } as Record<string, number>
  const parts = [...p.parts].sort((a, b) => (order[a.kind ?? ''] ?? 3) - (order[b.kind ?? ''] ?? 3))

  return (
    <div>
      <Link to="/" className="crumb">← Projects</Link>
      <div className="page-head">
        <div>
          <div className="row" style={{ margin: 0, gap: 12 }}>
            <h1 style={{ margin: 0 }}>{p.name}</h1>
            <span className={`badge badge-${st.tone}`}>{st.label}</span>
          </div>
          <p className="muted">
            {p.repoUrl} · branch <b>{p.branch}</b>
            {p.lastDeploy && <> · last deploy {when(p.lastDeploy.startedAt)}</>}
          </p>
        </div>
        <div className="page-actions">
          <button className="big" onClick={deploy} disabled={busy || !!p.deploying}>
            {p.deploying ? 'Deploying…' : busy ? 'Starting…' : 'Deploy'}
          </button>
          <button className="danger" onClick={() => setDeleting(true)}>
            Delete
          </button>
        </div>
      </div>
      {error && <p className="callout bad">{error}</p>}

      {job && (
        <div style={{ marginBottom: 24 }}>
          <LogStream jobId={job} onDone={load} />
        </div>
      )}

      <div className="row-between">
        <h2 style={{ margin: '8px 0 12px' }}>Parts</h2>
        <button className="ghost" onClick={startAdding} disabled={!!adding}>
          + Add a folder
        </button>
      </div>
      <div className="part-grid">
        {parts.map((x) => {
          const s = partState(x, p)
          const domain = x.site.domains?.[0]
          return (
            <Link to={`/apps/${x.id}`} key={x.id} className="part-card">
              <PartIcon kind={x.kind ?? 'frontend'} />
              <div className="body">
                <div className="title">
                  <span>{x.subdir === '.' ? x.name : x.subdir}</span>
                  <span className={`badge badge-${s.tone}`}>{s.label}</span>
                </div>
                <div className="meta">
                  {KIND_LABEL[x.kind ?? ''] ?? x.kind}
                  {x.kind === 'backend' && <> · port {x.port}</>}
                  {x.kind === 'frontend' && x.site.staticDir && <> · serves {x.site.staticDir}/</>}
                </div>
                <div className="meta">
                  {domain ? (
                    <a href={`https://${domain}`} target="_blank" rel="noreferrer" onClick={(e) => e.stopPropagation()}>
                      {domain} ↗
                    </a>
                  ) : x.kind === 'build' ? (
                    'built before the others'
                  ) : (
                    'no domain yet: open to add one'
                  )}
                </div>
              </div>
            </Link>
          )
        })}
      </div>

      {adding && (
        <div className="panel wide">
          <h3>Add folders</h3>
          {adding.length === 0 ? (
            <p className="muted">Every app folder in the repository is already part of this project.</p>
          ) : (
            adding.map((c, i) => <FolderEditor key={c.folder.path} choice={c} onChange={(n) => setAdding(adding.map((x, j) => (j === i ? n : x)))} />)
          )}
          <div className="row" style={{ marginTop: 14, marginBottom: 0 }}>
            <button onClick={() => saveAdded()} disabled={!adding.some((c) => c.kind !== 'skip')}>
              Add to project
            </button>
            <button className="quiet" onClick={() => setAdding(null)}>
              Cancel
            </button>
            <span className="hint">They're built from the next deploy.</span>
          </div>
        </div>
      )}

      <div className="tabs-pill" style={{ marginTop: 32 }}>
        {(
          [
            ['deploys', 'Deploys'],
            ['auto', 'Auto-deploy'],
            ['settings', 'Settings'],
          ] as [Tab, string][]
        ).map(([t, label]) => (
          <button key={t} className={tab === t ? 'on' : ''} onClick={() => setTab(t)}>
            {label}
          </button>
        ))}
      </div>

      {tab === 'deploys' &&
        (logs.length === 0 ? (
          <p className="muted">No deploys yet.</p>
        ) : (
          <table className="tool-table">
            <thead>
              <tr>
                <th>Started</th>
                <th>Trigger</th>
                <th>Result</th>
                <th>Finished</th>
                <th></th>
              </tr>
            </thead>
            <tbody>
              {logs.map((l) => (
                <tr key={l.id}>
                  <td>{when(l.startedAt)}</td>
                  <td className="muted">{l.trigger}</td>
                  <td>
                    <span className={`badge ${l.status === 'success' ? 'badge-ok' : l.status === 'failed' ? 'badge-error' : 'badge-busy'}`}>{l.status}</span>
                  </td>
                  <td className="muted">{when(l.finishedAt)}</td>
                  <td className="actions">
                    <button className="ghost" onClick={() => { setJob(l.jobId); window.scrollTo({ top: 0, behavior: 'smooth' }) }}>
                      View log
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        ))}
      {tab === 'auto' && <AutoDeployTab project={p} />}
      {tab === 'settings' && <SettingsTab project={p} onSaved={setP} />}

      {deleting && (
        <DeleteProjectDialog
          project={p}
          onCancel={() => setDeleting(false)}
          onDone={() => navigate('/')}
        />
      )}
      {sudo && (
        <SudoPrompt
          title={sudo.title}
          onCancel={() => setSudo(null)}
          onSubmit={async (pw) => {
            await sudo.run(pw)
            setSudo(null)
          }}
        />
      )}
    </div>
  )
}

function AutoDeployTab({ project }: { project: Project }) {
  const [base, setBase] = useState<string | null>(null)
  const [deliveries, setDeliveries] = useState<WebhookDelivery[]>([])
  useEffect(() => {
    api.webhookBase().then((b) => setBase(b.url)).catch(() => setBase(''))
    projects.webhookLog(project.id).then(setDeliveries).catch(() => {})
  }, [project.id])
  return (
    <div className="panel">
      <h3>Deploy on every push to {project.branch}</h3>
      {base === '' ? (
        <p className="callout warn">
          GitHub needs a public address to call. Give the console a domain, or set a webhook domain, on the{' '}
          <Link to="/system">Overview</Link> page first.
        </p>
      ) : (
        <>
          <ol className="steps">
            <li>
              On GitHub open the repository → <b>Settings</b> → <b>Webhooks</b> → <b>Add webhook</b>.
            </li>
            <li>
              Paste the URL and secret below, set the content type to <code>application/json</code>, keep “Just the push event”.
            </li>
          </ol>
          <CopyField label="Payload URL" value={`${base ?? '…'}/webhooks/${project.id}`} />
          <CopyField label="Secret" value={project.webhookSecret ?? ''} />
        </>
      )}
      <h4>Recent deliveries</h4>
      {deliveries.length === 0 ? (
        <p className="muted">Nothing has arrived yet.</p>
      ) : (
        <table className="tool-table">
          <tbody>
            {deliveries.map((d) => (
              <tr key={d.id}>
                <td className="muted">{when(d.at)}</td>
                <td>{d.event}</td>
                <td>
                  <span className={`badge ${d.result === 'deployed' ? 'badge-ok' : d.result === 'rejected' ? 'badge-error' : 'badge-missing'}`}>{d.result}</span>
                </td>
                <td className="muted">{d.detail}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  )
}

function SettingsTab({ project, onSaved }: { project: Project; onSaved: (p: Project) => void }) {
  const [branch, setBranch] = useState(project.branch)
  const [install, setInstall] = useState(project.installCmd)
  const [msg, setMsg] = useState('')
  const dirty = branch !== project.branch || install !== project.installCmd
  async function save() {
    setMsg('')
    try {
      onSaved(await projects.update(project.id, { branch, installCmd: install }))
      setMsg('Saved. It applies from the next deploy.')
    } catch (e) {
      setMsg((e as Error).message)
    }
  }
  return (
    <div className="panel">
      <div className="form" style={{ marginTop: 0 }}>
        <label>
          Branch
          <input value={branch} onChange={(e) => setBranch(e.target.value)} spellCheck={false} />
        </label>
        <label>
          Install command <span className="hint">runs once at the root before the builds; leave empty when each folder installs itself</span>
          <input value={install} onChange={(e) => setInstall(e.target.value)} spellCheck={false} />
        </label>
        <div className="row" style={{ margin: 0 }}>
          <button onClick={save} disabled={!dirty}>
            Save
          </button>
          {msg && <span className="hint">{msg}</span>}
        </div>
      </div>
      <table className="kv" style={{ marginTop: 20 }}>
        <tbody>
          <tr>
            <th>Code on the server</th>
            <td>
              <code>{project.workdir}</code>
            </td>
          </tr>
          <tr>
            <th>Repository access</th>
            <td>
              {{ system: 'the git access this server already has', ssh: 'a deploy key', token: 'an access token', none: 'public' }[project.accessMethod]}
            </td>
          </tr>
        </tbody>
      </table>
      <p className="muted">Each part's commands, domain and variables are on its own page: click it above.</p>
    </div>
  )
}

function DeleteProjectDialog({ project, onCancel, onDone }: { project: Project; onCancel: () => void; onDone: () => void }) {
  const [typed, setTyped] = useState('')
  const [dbs, setDbs] = useState<PgDatabase[]>([])
  const [db, setDb] = useState('')
  const [working, setWorking] = useState(false)
  const [error, setError] = useState('')
  const [askSudo, setAskSudo] = useState(false)
  const [result, setResult] = useState<{ removedFolder: string; problems: string[] } | null>(null)

  useEffect(() => {
    pg.status()
      .then((s) => (s.connected ? pg.databases() : []))
      .then((list) => setDbs(list.filter((d) => !d.protected)))
      .catch(() => {})
  }, [])

  const backends = project.parts.filter((x) => x.kind === 'backend')
  const domains = project.parts.flatMap((x) => x.site.domains ?? [])

  async function run(sudoPassword?: string) {
    setWorking(true)
    setError('')
    try {
      const r = await projects.remove(project.id, { sudoPassword, database: db || undefined })
      if (r.problems.length) setResult(r)
      else onDone()
    } catch (e) {
      if (e instanceof ApiError && e.code === 'needs_root') setAskSudo(true)
      else setError((e as Error).message)
      if (sudoPassword) throw e
    } finally {
      setWorking(false)
    }
  }

  if (result) {
    return (
      <div className="modal-overlay">
        <div className="modal">
          <h3>Deleted, with a few leftovers</h3>
          <ul className="steps">
            {result.problems.map((x) => (
              <li key={x}>{x}</li>
            ))}
          </ul>
          <button onClick={onDone}>OK</button>
        </div>
      </div>
    )
  }

  return (
    <div className="modal-overlay" onClick={onCancel}>
      <div className="modal" style={{ maxWidth: 520 }} onClick={(e) => e.stopPropagation()}>
        <h3>Delete {project.name}?</h3>
        <p className="muted">Everything deployhelper set up for it is removed from this server:</p>
        <ul className="steps">
          {domains.length > 0 && <li>its sites in Caddy: {domains.join(', ')}</li>}
          {backends.length > 0 && <li>{backends.length === 1 ? 'the backend service' : `${backends.length} backend services`} ({backends.map((b) => b.name).join(', ')})</li>}
          <li>environment variables, deploy key, webhook and deploy history with its logs</li>
          <li>
            {project.ownsFolder ? (
              <>
                the code: <code>{project.workdir}</code>
              </>
            ) : (
              <>
                the code in <code>{project.workdir}</code> stays: that folder was already there
              </>
            )}
          </li>
        </ul>
        {dbs.length > 0 && (
          <label className="field" style={{ marginTop: 12 }}>
            Also drop a database and its user?
            <select value={db} onChange={(e) => setDb(e.target.value)}>
              <option value="">No, keep the databases</option>
              {dbs.map((d) => (
                <option key={d.name} value={d.name}>
                  {d.name} (owner {d.owner})
                </option>
              ))}
            </select>
          </label>
        )}
        <p className="muted" style={{ marginTop: 12 }}>Your repository on GitHub isn't touched. Type <b>{project.name}</b> to confirm.</p>
        <input value={typed} onChange={(e) => setTyped(e.target.value)} placeholder={project.name} autoFocus />
        {error && <p className="error" style={{ marginTop: 8 }}>{error}</p>}
        <div className="button-row" style={{ marginBottom: 0 }}>
          <button className="danger" onClick={() => run()} disabled={typed !== project.name || working}>
            {working ? 'Deleting…' : db ? `Delete project and ${db}` : 'Delete project'}
          </button>
          <button className="ghost" onClick={onCancel}>
            Cancel
          </button>
        </div>
        {askSudo && (
          <SudoPrompt
            title={`Delete ${project.name}`}
            onCancel={() => setAskSudo(false)}
            onSubmit={async (pw) => {
              await run(pw)
              setAskSudo(false)
            }}
          />
        )}
      </div>
    </div>
  )
}
