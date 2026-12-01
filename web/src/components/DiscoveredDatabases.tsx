import { useCallback, useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { discovery } from '../api'
import { fmtBytes } from '../format'
import type { DbDiscovery } from '../types'
import FolderPicker from './FolderPicker'

// What database software is already on this server and which SQLite files sit in
// app folders. It only looks: nothing is connected, changed or read.
export default function DiscoveredDatabases({ onManagePostgres }: { onManagePostgres?: () => void }) {
  const [found, setFound] = useState<DbDiscovery | null>(null)
  const [extra, setExtra] = useState<string[]>([])
  const [error, setError] = useState('')
  const [picking, setPicking] = useState(false)

  const scan = useCallback((paths: string[]) => {
    setError('')
    discovery.databases(paths).then(setFound).catch((e: Error) => setError(e.message))
  }, [])
  useEffect(() => scan(extra), [scan, extra])

  const present = found?.engines.filter((e) => e.installed || e.running) ?? []

  return (
    <div className="panel">
      <div className="row-between">
        <h3 style={{ margin: 0 }}>Found on this server</h3>
        <button className="ghost" onClick={() => scan(extra)}>Rescan</button>
      </div>
      {error && <p className="error">{error}</p>}
      {!found ? (
        <p className="muted">scanning…</p>
      ) : (
        <>
          {present.length === 0 ? (
            <p className="muted">No database server found (PostgreSQL, MySQL/MariaDB, Redis or MongoDB).</p>
          ) : (
            <table className="tool-table">
              <thead>
                <tr><th>Engine</th><th>State</th><th>Port</th><th>Version</th><th></th></tr>
              </thead>
              <tbody>
                {present.map((e) => (
                  <tr key={e.id}>
                    <td><strong>{e.name}</strong>{e.managed && <span className="tag">managed here</span>}</td>
                    <td><span className={`badge ${e.running ? 'badge-ok' : 'badge-missing'}`}>{e.running ? 'running' : 'installed, not running'}</span></td>
                    <td>
                      {e.port ? e.port : '—'}{' '}
                      {e.exposure === 'public' && <span className="badge badge-error" title="reachable from outside this machine">public</span>}
                      {e.exposure === 'local' && <span className="muted">local only</span>}
                    </td>
                    <td className="muted">{e.version || '—'}</td>
                    <td className="actions">
                      {e.id === 'postgres' && onManagePostgres && !e.managed && e.running && (
                        <button className="ghost" onClick={onManagePostgres}>Connect to manage</button>
                      )}
                      {e.units.length > 0 && (
                        <Link className="link" to={`/services?unit=${encodeURIComponent(e.units[0])}`}>service</Link>
                      )}
                      {e.exposure === 'public' && <> <Link className="link" to="/firewall">ports</Link></>}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
          <p className="muted">
            PostgreSQL can be managed right here once connected. The others are shown so you know what's running and whether
            it's open to the internet; start, stop and read their logs on the Backends & services page.
          </p>

          <h4>SQLite files</h4>
          {found.sqlite.length === 0 ? (
            <p className="muted">No SQLite files found in your app folders.</p>
          ) : (
            <table className="tool-table">
              <thead><tr><th>File</th><th>Size</th><th>App</th></tr></thead>
              <tbody>
                {found.sqlite.map((f) => (
                  <tr key={f.path}>
                    <td><code>{f.path}</code></td>
                    <td className="muted">{fmtBytes(f.size)}</td>
                    <td>{f.app ? <Link to={`/apps/${f.appId}`}>{f.app}</Link> : <span className="muted">—</span>}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
          <div className="button-row" style={{ marginBottom: 0 }}>
            <button className="ghost" onClick={() => setPicking(true)}>Also look in a folder…</button>
            {extra.map((p) => (
              <span className="tag" key={p}>
                {p} <button className="link" style={{ background: 'none', border: 'none', cursor: 'pointer' }} onClick={() => setExtra(extra.filter((x) => x !== p))}>×</button>
              </span>
            ))}
          </div>
          <p className="muted">Searched: {found.scanned.join(', ') || 'nothing'}. Only real SQLite files are listed, and their contents are never read.</p>
        </>
      )}
      {picking && (
        <FolderPicker
          title="Look for SQLite files in…"
          onClose={() => setPicking(false)}
          onPick={(p) => {
            setPicking(false)
            if (!extra.includes(p)) setExtra([...extra, p])
          }}
        />
      )}
    </div>
  )
}
