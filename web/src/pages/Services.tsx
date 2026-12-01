import { useCallback, useEffect, useMemo, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { services } from '../api'
import { fmtBytes } from '../format'
import type { ServiceDetail, ServiceRow } from '../types'
import LiveLog from '../components/LiveLog'
import { useSudo } from '../components/useSudo'

type Filter = 'yours' | 'running' | 'failed' | 'all'

function stateClass(s: ServiceRow): string {
  if (s.active === 'failed') return 'badge-error'
  if (s.active === 'active') return 'badge-ok'
  return 'badge-missing'
}

const ACTIONS: { id: string; label: string; danger?: boolean }[] = [
  { id: 'start', label: 'Start' },
  { id: 'stop', label: 'Stop', danger: true },
  { id: 'restart', label: 'Restart' },
  { id: 'reload', label: 'Reload' },
  { id: 'enable', label: 'Enable at boot' },
  { id: 'disable', label: 'Disable at boot', danger: true },
]

export default function Services() {
  const [rows, setRows] = useState<ServiceRow[] | null>(null)
  const [filter, setFilter] = useState<Filter>('yours')
  const [q, setQ] = useState('')
  const [params, setParams] = useSearchParams()
  const selected = params.get('unit') ?? ''
  const [detail, setDetail] = useState<ServiceDetail | null>(null)
  const [showLogs, setShowLogs] = useState(false)
  const [loadError, setLoadError] = useState('')
  const [notice, setNotice] = useState('')
  const { act, error, prompt } = useSudo()

  const load = useCallback(() => {
    services.list().then(setRows).catch((e: Error) => setLoadError(e.message))
  }, [])
  useEffect(load, [load])

  useEffect(() => {
    setShowLogs(false)
    setNotice('')
    if (!selected) {
      setDetail(null)
      return
    }
    services.get(selected).then(setDetail).catch((e: Error) => setLoadError(e.message))
  }, [selected])

  const shown = useMemo(() => {
    const needle = q.trim().toLowerCase()
    return (rows ?? []).filter((r) => {
      if (r.load === 'not-found') return false
      if (filter === 'yours' && !(r.origin === 'custom' || r.app || r.self)) return false
      if (filter === 'running' && r.active !== 'active') return false
      if (filter === 'failed' && r.active !== 'failed') return false
      return !needle || r.name.toLowerCase().includes(needle) || r.description.toLowerCase().includes(needle)
    })
  }, [rows, filter, q])

  const counts = useMemo(() => {
    const list = (rows ?? []).filter((r) => r.load !== 'not-found')
    return {
      yours: list.filter((r) => r.origin === 'custom' || r.app || r.self).length,
      running: list.filter((r) => r.active === 'active').length,
      failed: list.filter((r) => r.active === 'failed').length,
      all: list.length,
    }
  }, [rows])

  function run(action: string, label: string) {
    if (!detail) return
    if (
      (action === 'stop' || action === 'disable') &&
      !confirm(`${label} ${detail.name}? ${action === 'stop' ? 'Anything that depends on it stops working.' : 'It will not start again after a reboot.'}`)
    )
      return
    void act(`${label} ${detail.name}`, async (pw) => {
      const d = await services.action(detail.unit, action, pw)
      if ('unit' in d) setDetail(d)
      setNotice(`${label}: done`)
      load()
    })
  }

  return (
    <div>
      <h1>Backends &amp; services</h1>
      <p className="muted">
        Your backend apps run on this server as systemd services, along with everything else the system runs (databases, web
        servers, ssh). They're all listed here, including ones deployhelper didn't create. Start, stop, restart, enable at
        boot, read the unit file and follow the live log. To see which website each backend belongs to, open{' '}
        <Link className="link" to="/apps">Sites &amp; apps</Link>.
      </p>
      {loadError && <p className="error">{loadError}</p>}

      <div className="tabs">
        {(['yours', 'running', 'failed', 'all'] as Filter[]).map((f) => (
          <button key={f} className={`tab ${filter === f ? 'active' : ''}`} onClick={() => setFilter(f)}>
            {{ yours: 'Yours', running: 'Running', failed: 'Failed', all: 'All' }[f]} ({counts[f]})
          </button>
        ))}
      </div>
      {filter === 'yours' && (
        <p className="muted">
          Services created by hand (unit files in <code>/etc/systemd/system</code>) and the ones deployhelper manages.
          Services that came with a package, like <code>nginx</code> or <code>ssh</code>, are under Running or All.
        </p>
      )}
      <div className="row">
        <input value={q} onChange={(e) => setQ(e.target.value)} placeholder="search services" />
        <button className="ghost" onClick={load}>Rescan</button>
      </div>

      <div className="split">
        <div className="split-list">
          {rows === null ? (
            <p className="muted">scanning…</p>
          ) : (
            <table className="tool-table">
              <thead>
                <tr><th>Service</th><th>State</th><th>At boot</th></tr>
              </thead>
              <tbody>
                {shown.map((s) => (
                  <tr
                    key={s.unit}
                    className={s.unit === selected ? 'row-selected' : ''}
                    onClick={() => setParams({ unit: s.unit })}
                    style={{ cursor: 'pointer' }}
                  >
                    <td>
                      <strong>{s.name}</strong>
                      {s.app && <span className="tag">app</span>}
                      {s.origin === 'custom' && !s.app && <span className="tag">custom</span>}
                      <div className="muted">{s.description}</div>
                    </td>
                    <td><span className={`badge ${stateClass(s)}`}>{s.active === 'active' ? s.sub : s.active}</span></td>
                    <td className="muted">{s.enabled}</td>
                  </tr>
                ))}
                {shown.length === 0 && (
                  <tr><td colSpan={3} className="muted">Nothing here. Try another tab or clear the search.</td></tr>
                )}
              </tbody>
            </table>
          )}
        </div>

        <div className="split-detail">
          {!detail ? (
            <div className="panel"><p className="muted" style={{ margin: 0 }}>Pick a service to manage it.</p></div>
          ) : (
            <div className="panel">
              <div className="row-between">
                <h3 style={{ margin: 0 }}>{detail.name}</h3>
                <span className={`badge ${stateClass(detail)}`}>{detail.active === 'active' ? detail.sub : detail.active}</span>
              </div>
              <p className="muted">{detail.description}</p>
              {detail.app && (
                <p className="callout">
                  deployhelper runs this for the app <Link to={`/apps/${detail.appId}`}>{detail.app}</Link>. Deploy and settings live on its page.
                </p>
              )}
              {error && <p className="error">{error}</p>}
              {notice && <p className="muted">{notice}</p>}
              <div className="button-row" style={{ margin: '8px 0 14px' }}>
                {ACTIONS.map((a) => (
                  <button
                    key={a.id}
                    className={a.danger ? 'ghost' : undefined}
                    disabled={detail.protected && (a.id === 'stop' || a.id === 'disable' || a.id === 'restart')}
                    title={detail.protected && a.danger ? detail.why : undefined}
                    onClick={() => run(a.id, a.label)}
                  >
                    {a.label}
                  </button>
                ))}
              </div>
              {detail.protected && <p className="muted">Stop, restart and disable are off for this one: {detail.why}.</p>}

              <table className="kv">
                <tbody>
                  <tr><th>Runs</th><td><code>{detail.execStart || '—'}</code></td></tr>
                  <tr><th>Folder</th><td><code>{detail.workingDirectory || '—'}</code></td></tr>
                  <tr><th>User</th><td>{detail.user || 'root'}</td></tr>
                  <tr><th>Enabled at boot</th><td>{detail.enabled || '—'}</td></tr>
                  <tr><th>Running since</th><td>{detail.activeSince || '—'}</td></tr>
                  <tr><th>Memory</th><td>{detail.memoryBytes > 0 ? fmtBytes(detail.memoryBytes) : '—'}</td></tr>
                  <tr><th>Restarts</th><td>{detail.restarts}</td></tr>
                  <tr><th>Unit file</th><td><code>{detail.path || '—'}</code></td></tr>
                </tbody>
              </table>

              <div className="button-row">
                <button className="ghost" onClick={() => setShowLogs((v) => !v)}>
                  {showLogs ? 'Hide live log' : 'Live log'}
                </button>
              </div>
              {showLogs && <LiveLog source={`unit:${detail.unit}`} />}

              <h4>Unit file</h4>
              <pre className="code-block">{detail.unitFile || 'No unit file to show.'}</pre>
              <p className="muted">
                To change the unit file itself, use the <Link to="/terminal">Terminal</Link>, then
                <code> systemctl daemon-reload</code>.
              </p>
            </div>
          )}
        </div>
      </div>
      {prompt}
    </div>
  )
}
