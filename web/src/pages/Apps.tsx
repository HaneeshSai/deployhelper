import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { api } from '../api'
import type { App } from '../types'

export default function Apps() {
  const [apps, setApps] = useState<App[]>([])
  const [loading, setLoading] = useState(true)

  useEffect(() => {
    api.listApps().then((a) => setApps(a ?? [])).finally(() => setLoading(false))
  }, [])

  return (
    <div>
      <div className="row-between">
        <h1>Apps</h1>
        <Link to="/apps/new">
          <button>+ New app</button>
        </Link>
      </div>

      {loading ? (
        <p>loading…</p>
      ) : apps.length === 0 ? (
        <p className="muted">No apps registered yet.</p>
      ) : (
        <div className="app-grid">
          {apps.map((a) => (
            <Link to={`/apps/${a.id}`} key={a.id} className="app-card">
              <h3>{a.name}</h3>
              <p className="muted">{a.repoUrl}</p>
              <p className="muted">
                {a.runtime || 'unspecified'} · port {a.port || '—'} {a.domain && `· ${a.domain}`}
              </p>
            </Link>
          ))}
        </div>
      )}
    </div>
  )
}
