import { useCallback, useEffect, useState, type FormEvent } from 'react'
import { Link } from 'react-router-dom'
import { api, fw } from '../api'
import type { FwRule, FwStatus, ListeningPort } from '../types'
import SudoPrompt from '../components/SudoPrompt'

type Pending = { title: string; run: (password?: string) => Promise<void> }

export default function Firewall() {
  const [ports, setPorts] = useState<ListeningPort[]>([])
  const [status, setStatus] = useState<FwStatus | null>(null)
  const [isRoot, setIsRoot] = useState<boolean | null>(null)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [pending, setPending] = useState<Pending | null>(null)

  const [newPort, setNewPort] = useState('')
  const [newProto, setNewProto] = useState('tcp')

  const loadPorts = useCallback(() => {
    fw.ports().then(setPorts).catch((err) => setError((err as Error).message))
  }, [])

  const loadStatus = useCallback(async (password?: string) => {
    setStatus(await fw.status(password))
  }, [])

  useEffect(() => {
    loadPorts()
    api.systemInfo().then(async (i) => {
      setIsRoot(i.root)
      // As root there's no password to ask for, so show the rules straight away.
      if (i.root) {
        try {
          await loadStatus()
        } catch (err) {
          setError((err as Error).message)
        }
      }
    })
  }, [loadPorts, loadStatus])

  // Runs an action that needs root. Off a server, ask for the sudo password first.
  function withRoot(title: string, run: (password?: string) => Promise<void>) {
    setError('')
    setNotice('')
    if (isRoot) {
      run().catch((err) => setError((err as Error).message))
    } else {
      setPending({ title, run })
    }
  }

  const refreshAll = async (password?: string) => {
    await loadStatus(password)
    loadPorts()
  }

  function open(e: FormEvent) {
    e.preventDefault()
    withRoot(`Open port ${newPort}`, async (pw) => {
      await fw.allow(newPort, newProto, pw)
      setNewPort('')
      await refreshAll(pw)
    })
  }

  function close(r: FwRule) {
    const label = `${r.port}${r.proto ? '/' + r.proto : ''}`
    if (!confirm(`Close port ${label}? Anything using it will stop being reachable from outside.`)) return
    withRoot(`Close port ${label}`, async (pw) => {
      await fw.remove(r.port.replace('-', ':'), r.proto || 'tcp', pw)
      await refreshAll(pw)
    })
  }

  function enable() {
    withRoot('Turn the firewall on', async (pw) => {
      const res = await fw.enable(pw)
      setNotice(res.message)
      await refreshAll(pw)
    })
  }

  function disable() {
    if (!confirm('Turn the firewall off? Every service listening on a public address becomes reachable from the internet.')) return
    withRoot('Turn the firewall off', async (pw) => {
      await fw.disable(pw)
      await refreshAll(pw)
    })
  }

  const publicCount = ports.filter((p) => p.exposure === 'public').length

  return (
    <div>
      <h1>Ports &amp; firewall</h1>
      <p className="muted">
        See what's listening on this server and control which ports the firewall lets through.
      </p>
      {error && <p className="error">{error}</p>}
      {notice && <p className="callout">{notice}</p>}

      <h2>Firewall</h2>
      {status === null ? (
        <div className="panel">
          <p className="muted" style={{ marginTop: 0 }}>
            Reading the firewall's rules needs root.
          </p>
          <button
            onClick={() =>
              withRoot('Read firewall rules', async (pw) => {
                await loadStatus(pw)
              })
            }
            disabled={isRoot === null}
          >
            Load firewall rules
          </button>
        </div>
      ) : !status.installed ? (
        <div className="panel">
          <p className="muted" style={{ margin: 0 }}>
            No firewall is installed. Install one from the <Link to="/">System page</Link> (choose
            your distro first), then come back.
          </p>
        </div>
      ) : (
        <>
          <div className="row-between" style={{ marginBottom: 10 }}>
            <p style={{ margin: 0 }}>
              <span className={`badge ${status.active ? 'badge-ok' : 'badge-error'}`}>
                {status.active ? 'on' : 'off'}
              </span>{' '}
              <span className="muted">{status.backend}</span>
            </p>
            {status.active ? (
              <button className="ghost" onClick={disable}>Turn off</button>
            ) : (
              <button onClick={enable}>Turn on</button>
            )}
          </div>

          {!status.active && (
            <p className="callout" style={{ marginTop: 0 }}>
              The firewall is off, so {publicCount} listening service{publicCount === 1 ? '' : 's'} on a public address
              {publicCount === 1 ? ' is' : ' are'} reachable from the internet. Turning it on opens SSH
              ({status.protected?.join(', ')}) and this panel first so you stay connected.
            </p>
          )}

          <table className="tool-table" style={{ marginTop: 0 }}>
            <thead>
              <tr>
                <th>Rule</th>
                <th>Action</th>
                <th>From</th>
                <th></th>
              </tr>
            </thead>
            <tbody>
              {(status.rules ?? []).map((r, i) => (
                <tr key={i}>
                  <td>
                    {r.service || `${r.port}${r.proto ? '/' + r.proto : ''}`}
                    {r.protected && <span className="tag">needed for access</span>}
                  </td>
                  <td className="muted">{r.action}</td>
                  <td className="muted">{r.from}</td>
                  <td className="actions">
                    {r.managed && (
                      <button className="danger" onClick={() => close(r)}>Close</button>
                    )}
                  </td>
                </tr>
              ))}
              {(status.rules ?? []).length === 0 && (
                <tr><td colSpan={4} className="muted">No rules.</td></tr>
              )}
            </tbody>
          </table>
          <p className="hint" style={{ marginTop: 6 }}>
            Rules limited to a source address, port lists and named services are shown but managed from the
            terminal.
          </p>

          <form className="row" onSubmit={open} style={{ marginTop: 14 }}>
            <input
              value={newPort}
              onChange={(e) => setNewPort(e.target.value)}
              placeholder="Port, e.g. 8080 or 6000-6100"
              style={{ maxWidth: 260 }}
              required
            />
            <select value={newProto} onChange={(e) => setNewProto(e.target.value)} style={{ maxWidth: 110 }}>
              <option value="tcp">tcp</option>
              <option value="udp">udp</option>
              <option value="both">both</option>
            </select>
            <button type="submit">Open port</button>
          </form>
        </>
      )}

      <div className="row-between" style={{ marginTop: 30 }}>
        <h2 style={{ margin: 0 }}>Listening now</h2>
        <button className="ghost" onClick={loadPorts}>Refresh</button>
      </div>
      <p className="muted" style={{ marginTop: 6 }}>
        <b>Public</b> means the service accepts connections on every network interface, so with no firewall
        the internet can reach it. <b>Local</b> means only this machine can. Apps behind Caddy should stay local.
      </p>
      <table className="tool-table" style={{ marginTop: 6 }}>
        <thead>
          <tr>
            <th>Port</th>
            <th>Used by</th>
            <th>Reachable</th>
            <th>Listening on</th>
          </tr>
        </thead>
        <tbody>
          {ports.map((p) => (
            <tr key={`${p.proto}${p.port}`}>
              <td>{p.port}<span className="muted">/{p.proto}</span></td>
              <td>
                {p.app ?? (p.process || <span className="muted">—</span>)}
                {p.app && p.process && <span className="muted"> ({p.process})</span>}
                {p.protected && <span className="tag">needed for access</span>}
              </td>
              <td>
                <span className={`badge ${p.exposure === 'public' ? 'badge-error' : 'badge-ok'}`}>
                  {p.exposure === 'public' ? 'public' : 'local only'}
                </span>
              </td>
              <td className="muted" style={{ fontFamily: 'var(--font-mono)', fontSize: 12 }}>
                {p.addresses.join(', ')}
              </td>
            </tr>
          ))}
        </tbody>
      </table>

      {pending && (
        <SudoPrompt
          title={pending.title}
          onCancel={() => setPending(null)}
          onSubmit={async (password) => {
            await pending.run(password)
            setPending(null)
          }}
        />
      )}
    </div>
  )
}
