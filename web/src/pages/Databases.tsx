import { useEffect, useState, type FormEvent } from 'react'
import { Link } from 'react-router-dom'
import { pg } from '../api'
import { fmtBytes } from '../format'
import type { PgDatabase, PgRole, PgStatus } from '../types'
import CopyField from '../components/CopyField'
import SudoPrompt from '../components/SudoPrompt'
import DiscoveredDatabases from '../components/DiscoveredDatabases'

type Secret = { title: string; fields: { label: string; value: string }[] }

export default function Databases() {
  const [status, setStatus] = useState<PgStatus | null>(null)
  const [dbs, setDbs] = useState<PgDatabase[]>([])
  const [roles, setRoles] = useState<PgRole[]>([])
  const [error, setError] = useState('')
  const [connecting, setConnecting] = useState(false)
  const [askSudo, setAskSudo] = useState(false)
  const [secret, setSecret] = useState<Secret | null>(null)

  const [newApp, setNewApp] = useState('')
  const [creating, setCreating] = useState(false)
  const [newRole, setNewRole] = useState('')

  async function load() {
    setError('')
    try {
      const st = await pg.status()
      setStatus(st)
      if (st.connected) {
        const [d, r] = await Promise.all([pg.databases(), pg.roles()])
        setDbs(d)
        setRoles(r)
      }
    } catch (err) {
      setError((err as Error).message)
    }
  }

  useEffect(() => {
    load()
  }, [])

  function connect() {
    if (status?.needsPassword) {
      setAskSudo(true)
      return
    }
    void runConnect()
  }

  async function runConnect(sudoPassword?: string) {
    setConnecting(true)
    setError('')
    try {
      setStatus(await pg.connect(sudoPassword))
      await load()
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setConnecting(false)
    }
  }

  async function provision(e: FormEvent) {
    e.preventDefault()
    setCreating(true)
    setError('')
    try {
      const c = await pg.provision(newApp)
      setSecret({
        title: `Database "${c.database}" is ready`,
        fields: [
          { label: 'Connection string', value: c.url },
          { label: 'Host', value: c.host },
          { label: 'Port', value: c.port },
          { label: 'Database', value: c.database },
          { label: 'User', value: c.user },
          { label: 'Password', value: c.password },
        ],
      })
      setNewApp('')
      await load()
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setCreating(false)
    }
  }

  async function dropDatabase(d: PgDatabase) {
    const typed = prompt(`This permanently deletes "${d.name}" and all its data.\nType the database name to confirm:`)
    if (typed !== d.name) return
    setError('')
    try {
      await pg.dropDatabase(d.name)
      await load()
    } catch (err) {
      setError((err as Error).message)
    }
  }

  async function addRole(e: FormEvent) {
    e.preventDefault()
    setError('')
    try {
      const r = await pg.createRole(newRole)
      setSecret({
        title: `Role "${r.name}" created`,
        fields: [
          { label: 'User', value: r.name },
          { label: 'Password', value: r.password },
        ],
      })
      setNewRole('')
      await load()
    } catch (err) {
      setError((err as Error).message)
    }
  }

  async function resetPassword(r: PgRole) {
    if (!confirm(`Generate a new password for "${r.name}"? Apps using the old one will stop connecting.`)) return
    setError('')
    try {
      const res = await pg.resetPassword(r.name)
      setSecret({
        title: `New password for "${res.name}"`,
        fields: [
          { label: 'User', value: res.name },
          { label: 'Password', value: res.password },
        ],
      })
    } catch (err) {
      setError((err as Error).message)
    }
  }

  async function dropRole(r: PgRole) {
    if (!confirm(`Drop role "${r.name}"? It can't own databases or objects.`)) return
    setError('')
    try {
      await pg.dropRole(r.name)
      await load()
    } catch (err) {
      setError((err as Error).message)
    }
  }

  if (!status) return <p className="muted">{error || 'checking PostgreSQL…'}</p>


  return (
    <div>
      <h1>Databases</h1>
      <p className="muted">
        {status.connected
          ? `PostgreSQL ${status.version} on ${status.host}:${status.port}`
          : 'Create databases and users, browse tables and run SQL — no separate client needed.'}
      </p>
      {error && <p className="error">{error}</p>}

      <DiscoveredDatabases onManagePostgres={status.connected ? undefined : connect} />

      {!status.connected && (
        <div className="panel">
          <h3>Connect PostgreSQL</h3>
          {status.error && <p className="error">Could not connect: {status.error}</p>}
          {!status.installed ? (
            <p className="muted">
              PostgreSQL isn't installed on this server. Install it from the <Link to="/">System page</Link>{' '}
              first, then come back.
            </p>
          ) : (
            <>
              <p className="muted">
                This creates a <code>deployhelper_admin</code> role and lets password logins over
                127.0.0.1 in <code>pg_hba.conf</code> (a backup is saved next to it). Your existing
                databases and roles aren't touched.
                {status.needsPassword && ' You\'ll be asked for your sudo password, used once and never stored.'}
              </p>
              <button onClick={connect} disabled={connecting}>
                {connecting ? 'Connecting…' : 'Connect PostgreSQL'}
              </button>
              <p className="hint" style={{ marginTop: 10 }}>
                Prefer to manage credentials yourself? Set <code>POSTGRES_ADMIN_URL</code> in{' '}
                <code>agent/.env</code> to a superuser connection URL and restart the agent.
              </p>
            </>
          )}
        </div>
      )}

      {askSudo && (
        <SudoPrompt
          title="Connect PostgreSQL"
          onCancel={() => setAskSudo(false)}
          onSubmit={async (password) => {
            setStatus(await pg.connect(password))
            setAskSudo(false)
            await load()
          }}
        />
      )}

      {status.connected && (
        <>
          <div className="panel">
            <h3>New app database</h3>
            <p className="muted">
              Creates a database and a user of the same name that owns it, with a generated
              password and a ready-to-paste connection string.
            </p>
            <form className="row" onSubmit={provision}>
              <input
                value={newApp}
                onChange={(e) => setNewApp(e.target.value.toLowerCase())}
                placeholder="my_app"
                pattern="[a-z_][a-z0-9_]{0,62}"
                title="Lowercase letters, digits and underscores"
                required
              />
              <button type="submit" disabled={creating}>
                {creating ? 'Creating…' : 'Create'}
              </button>
            </form>
          </div>

          {secret && (
            <div className="panel secret">
              <div className="row-between">
                <h3>{secret.title}</h3>
                <button className="ghost" onClick={() => setSecret(null)}>
                  Dismiss
                </button>
              </div>
              <p className="callout" style={{ marginTop: 0 }}>
                Copy the password now. It isn't shown again, but you can generate a new one from the
                roles list.
              </p>
              {secret.fields.map((f) => (
                <CopyField key={f.label} label={f.label} value={f.value} />
              ))}
            </div>
          )}

          <h2>Databases</h2>
          <table className="tool-table">
            <thead>
              <tr>
                <th>Name</th>
                <th>Owner</th>
                <th>Size</th>
                <th></th>
              </tr>
            </thead>
            <tbody>
              {dbs.map((d) => (
                <tr key={d.name}>
                  <td>
                    <Link to={`/databases/${d.name}`} className="link">
                      {d.name}
                    </Link>
                    {d.protected && <span className="tag">system</span>}
                  </td>
                  <td className="muted">{d.owner}</td>
                  <td className="muted">{fmtBytes(d.sizeBytes)}</td>
                  <td className="actions">
                    <Link to={`/databases/${d.name}`}>
                      <button className="ghost">Open</button>
                    </Link>
                    {!d.protected && (
                      <button className="danger" onClick={() => dropDatabase(d)}>
                        Drop
                      </button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>

          <h2>Roles</h2>
          <table className="tool-table">
            <thead>
              <tr>
                <th>Name</th>
                <th>Access</th>
                <th>Owns</th>
                <th></th>
              </tr>
            </thead>
            <tbody>
              {roles.map((r) => (
                <tr key={r.name}>
                  <td>
                    {r.name}
                    {r.protected && <span className="tag">system</span>}
                  </td>
                  <td className="muted">
                    {r.superuser ? 'superuser' : r.canLogin ? 'can log in' : 'group (no login)'}
                  </td>
                  <td className="muted">
                    {r.databases} database{r.databases === 1 ? '' : 's'}
                  </td>
                  <td className="actions">
                    {r.canLogin && !r.superuser && (
                      <button className="ghost" onClick={() => resetPassword(r)}>
                        Reset password
                      </button>
                    )}
                    {!r.protected && (
                      <button className="danger" onClick={() => dropRole(r)}>
                        Drop
                      </button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>

          <form className="row" onSubmit={addRole} style={{ marginTop: 14 }}>
            <input
              value={newRole}
              onChange={(e) => setNewRole(e.target.value.toLowerCase())}
              placeholder="new_role"
              pattern="[a-z_][a-z0-9_]{0,62}"
              title="Lowercase letters, digits and underscores"
              required
            />
            <button type="submit" className="ghost">
              Add role
            </button>
          </form>
        </>
      )}
    </div>
  )
}
