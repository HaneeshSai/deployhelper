import { useEffect, useState, type FormEvent } from 'react'
import { Link } from 'react-router-dom'
import { api } from '../api'
import type { DistroInfo, Tool } from '../types'
import LogStream from '../components/LogStream'
import SudoPrompt from '../components/SudoPrompt'
import WebhookDomainPanel from '../components/WebhookDomainPanel'
import AppsFolderPanel from '../components/AppsFolderPanel'
import ConsoleDomainPanel from '../components/ConsoleDomainPanel'

const INSTALL_EXAMPLE: Record<string, string> = {
  apt: 'apt-get install -y <package>',
  dnf: 'dnf install -y <package>',
  pacman: 'pacman -S --noconfirm <package>',
}

export default function Dashboard() {
  const [tools, setTools] = useState<Tool[]>([])
  const [loading, setLoading] = useState(true)
  const [activeJob, setActiveJob] = useState<string | null>(null)
  const [distro, setDistro] = useState<DistroInfo | null>(null)
  const [choice, setChoice] = useState('')
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')

  const [customName, setCustomName] = useState('')
  const [customCheck, setCustomCheck] = useState('')
  const [customInstall, setCustomInstall] = useState('')
  const [adding, setAdding] = useState(false)
  const [sudoTool, setSudoTool] = useState<Tool | null>(null)

  function refreshTools() {
    api.systemStatus().then(setTools).finally(() => setLoading(false))
  }

  useEffect(() => {
    api.getDistro().then((d) => {
      setDistro(d)
      setChoice(d.selected || d.detected || d.options[0]?.id || '')
    })
    refreshTools()
  }, [])

  async function saveDistro() {
    setSaving(true)
    setError('')
    try {
      await api.setDistro(choice)
      setDistro(await api.getDistro())
      refreshTools()
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setSaving(false)
    }
  }

  // Built-in installs need root. When the agent isn't root, ask for the sudo
  // password first instead of failing.
  function install(t: Tool) {
    if (!t.custom && !isRoot) {
      setSudoTool(t)
      return
    }
    void runInstall(t)
  }

  async function runInstall(t: Tool) {
    setError('')
    try {
      const { jobId } = t.custom ? await api.installCustomTool(t.id!) : await api.installTool(t.name)
      setActiveJob(jobId)
    } catch (err) {
      setError((err as Error).message)
    }
  }

  async function removeCustom(t: Tool) {
    if (!confirm(`Remove "${t.name}" from the list? This does not uninstall it.`)) return
    setError('')
    try {
      await api.deleteCustomTool(t.id!)
      refreshTools()
    } catch (err) {
      setError((err as Error).message)
    }
  }

  async function addCustom(e: FormEvent, thenInstall: boolean) {
    e.preventDefault()
    setAdding(true)
    setError('')
    try {
      const created = await api.createCustomTool({
        name: customName,
        checkCmd: customCheck,
        installCmd: customInstall,
      })
      setCustomName('')
      setCustomCheck('')
      setCustomInstall('')
      if (thenInstall) {
        const { jobId } = await api.installCustomTool(created.id)
        setActiveJob(jobId)
      }
      refreshTools()
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setAdding(false)
    }
  }

  const selected = distro?.options.find((o) => o.id === distro.selected)
  const dirty = distro !== null && choice !== distro.selected
  const confirmed = !!distro?.selected
  const isRoot = distro?.root ?? true
  const pm = distro?.options.find((o) => o.id === choice)?.pkgManager ?? ''

  return (
    <div>
      <h1>Server overview</h1>

      <div className="panel">
        <h3>Server distro</h3>
        <p className="muted">
          Built-in installs use apt, dnf or pacman depending on this.
        </p>
        {distro && (
          <div className="row">
            <select value={choice} onChange={(e) => setChoice(e.target.value)}>
              {distro.options.map((o) => (
                <option key={o.id} value={o.id}>
                  {o.name} ({o.pkgManager})
                  {o.id === distro.detected ? ' — detected' : ''}
                </option>
              ))}
            </select>
            <button onClick={saveDistro} disabled={saving || (!dirty && confirmed)}>
              {confirmed ? (dirty ? 'Change' : 'Saved') : 'Confirm'}
            </button>
          </div>
        )}
        {distro && !isRoot && (
          <p className="callout">
            The agent isn't running as root, so built-in installs will ask for your sudo password
            (used once for that install, never stored).
          </p>
        )}
        {!confirmed && (
          <p className="callout">
            Built-in Install buttons stay disabled until you confirm your distro above. Custom
            tools and the <Link to="/terminal">terminal</Link> work without it.
          </p>
        )}
      </div>

      <p className="muted">
        Runtimes and tools for this server. Install what's missing with one click — output
        streams live below.
      </p>
      {error && <p className="error">{error}</p>}

      {loading ? (
        <p>checking…</p>
      ) : (
        <table className="tool-table">
          <thead>
            <tr>
              <th>Tool</th>
              <th>Status</th>
              <th>Version</th>
              <th></th>
            </tr>
          </thead>
          <tbody>
            {tools.map((t) => (
              <tr key={t.id ?? t.name}>
                <td>
                  {t.name === 'firewall' && selected ? `firewall (${selected.firewall})` : t.name}
                  {t.custom && <span className="tag">custom</span>}
                </td>
                <td>
                  <span className={`badge ${t.installed ? 'badge-ok' : 'badge-missing'}`}>
                    {t.installed ? 'installed' : t.checkable ? 'missing' : 'unchecked'}
                  </span>
                </td>
                <td className="muted">{t.version ?? '—'}</td>
                <td className="actions">
                  {t.custom ? (
                    <>
                      <button className="ghost" onClick={() => install(t)}>
                        {t.installed ? 'Reinstall' : 'Install'}
                      </button>
                      <button className="ghost" onClick={() => removeCustom(t)}>
                        Remove
                      </button>
                    </>
                  ) : (
                    !t.installed && (
                      <button
                        onClick={() => install(t)}
                        disabled={!confirmed}
                        title={confirmed ? undefined : 'Confirm your distro above first'}
                      >
                        Install
                      </button>
                    )
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}

      <button className="ghost" onClick={refreshTools} style={{ marginTop: '1rem' }}>
        Refresh
      </button>

      {sudoTool && (
        <SudoPrompt
          title={`Install ${sudoTool.name}`}
          onCancel={() => setSudoTool(null)}
          onSubmit={async (password) => {
            const { jobId } = await api.installTool(sudoTool.name, password)
            setActiveJob(jobId)
            setSudoTool(null)
          }}
        />
      )}

      {activeJob && (
        <div style={{ marginTop: '1.5rem' }}>
          <LogStream jobId={activeJob} onDone={refreshTools} />
        </div>
      )}

      <AppsFolderPanel />
      <ConsoleDomainPanel />
      <WebhookDomainPanel />

      <h2>Add a custom tool</h2>
      <div className="panel">
        <p className="muted">
          Anything not in the list — Zig, Deno, Redis, a vendor's own script. Give it an install
          command and it shows up above. Runs as the user the agent runs as (root on a standard
          install). For a one-off, use the <Link to="/terminal">terminal</Link> instead.
        </p>
        <form className="form" onSubmit={(e) => addCustom(e, false)}>
          <label>
            Name
            <input
              value={customName}
              onChange={(e) => setCustomName(e.target.value)}
              placeholder="zig"
              maxLength={40}
              required
            />
          </label>
          <label>
            Check command (optional)
            <input
              value={customCheck}
              onChange={(e) => setCustomCheck(e.target.value)}
              placeholder="zig version"
            />
            <span className="hint">
              Exit code 0 means installed; the first line of output is shown as the version.
            </span>
          </label>
          <label>
            Install command
            <textarea
              value={customInstall}
              onChange={(e) => setCustomInstall(e.target.value)}
              placeholder={INSTALL_EXAMPLE[pm] ?? 'e.g. curl -fsSL https://example.com/install.sh | bash'}
              rows={4}
              required
            />
            <span className="hint">Runs with bash; the first failing line stops the script.</span>
          </label>
          <div className="button-row" style={{ margin: 0 }}>
            <button type="submit" disabled={adding}>
              Add tool
            </button>
            <button
              type="button"
              className="ghost"
              disabled={adding}
              onClick={(e) => addCustom(e, true)}
            >
              Add and install
            </button>
          </div>
        </form>
      </div>
    </div>
  )
}
