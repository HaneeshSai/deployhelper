import { useState, type FormEvent } from 'react'
import type { App, UpdateAppBody } from '../types'
import { RUNTIME_OPTIONS } from '../runtimes'

// How the app is built and run. Read-only until Edit is pressed. The name,
// folder and repository are fixed: the repository has its own access panel.
export default function AppSettings({
  app,
  editing,
  onEditingChange,
  onSave,
}: {
  app: App
  editing: boolean
  onEditingChange: (editing: boolean) => void
  // Resolves when the change is finished. Rejects with the message to show.
  onSave: (body: UpdateAppBody) => Promise<void>
}) {
  const [draft, setDraft] = useState<UpdateAppBody>(fromApp(app))
  const [error, setError] = useState('')
  const [saving, setSaving] = useState(false)
  const isStatic = draft.runtime === 'static'

  function edit() {
    setDraft(fromApp(app))
    setError('')
    onEditingChange(true)
  }

  async function submit(e: FormEvent) {
    e.preventDefault()
    setSaving(true)
    setError('')
    try {
      await onSave({ ...draft, port: Number(draft.port) || 0 })
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setSaving(false)
    }
  }

  const set = <K extends keyof UpdateAppBody>(k: K, v: UpdateAppBody[K]) => setDraft((d) => ({ ...d, [k]: v }))

  if (!editing) {
    return (
      <>
        <table className="tool-table">
          <tbody>
            <tr><td>Branch</td><td>{app.branch}</td></tr>
            <tr><td>Runtime</td><td>{RUNTIME_OPTIONS.find((o) => o.value === app.runtime)?.label ?? app.runtime}</td></tr>
            <tr><td>Folder</td><td>{app.workdir}</td></tr>
            <tr><td>Install cmd</td><td style={{ whiteSpace: 'pre-wrap' }}>{app.installCmd || '—'}</td></tr>
            <tr><td>Build cmd</td><td>{app.buildCmd || '—'}</td></tr>
            <tr><td>Start cmd</td><td>{app.startCmd || '—'}</td></tr>
            <tr><td>Port</td><td>{app.port || '—'}</td></tr>
          </tbody>
        </table>
        <div className="button-row" style={{ marginTop: 12 }}>
          <button className="ghost" onClick={edit}>Edit settings</button>
        </div>
      </>
    )
  }

  return (
    <form className="form" onSubmit={submit} style={{ marginTop: 0 }}>
      <label>
        Branch
        <input value={draft.branch} onChange={(e) => set('branch', e.target.value)} required />
      </label>
      <label>
        Runtime
        <select value={draft.runtime} onChange={(e) => set('runtime', e.target.value)}>
          {RUNTIME_OPTIONS.map((o) => (
            <option key={o.value} value={o.value}>{o.label}</option>
          ))}
        </select>
        <span className="hint">Changing this doesn't rewrite your commands; edit them below.</span>
      </label>
      <label>
        Install command
        <textarea className="code-edit" rows={2} spellCheck={false} value={draft.installCmd} onChange={(e) => set('installCmd', e.target.value)} />
        <span className="hint">One command per line; a line that fails stops the deploy.</span>
      </label>
      <label>
        Build command
        <textarea className="code-edit" rows={2} spellCheck={false} value={draft.buildCmd} onChange={(e) => set('buildCmd', e.target.value)} />
      </label>
      {!isStatic && (
        <>
          <label>
            Start command
            <input value={draft.startCmd} onChange={(e) => set('startCmd', e.target.value)} required />
          </label>
          <label>
            Port
            <input type="number" min={0} max={65535} value={draft.port} onChange={(e) => set('port', Number(e.target.value))} />
            <span className="hint">
              If this app is published on a domain, changing the port also updates Caddy.
            </span>
          </label>
        </>
      )}
      <p className="hint" style={{ margin: 0 }}>
        The new commands are used from the next deploy. A running service keeps its old start command and port
        until you update it.
      </p>
      {error && <p className="error">{error}</p>}
      <div className="button-row" style={{ marginBottom: 0 }}>
        <button type="submit" disabled={saving}>{saving ? 'Saving…' : 'Save changes'}</button>
        <button type="button" className="ghost" onClick={() => onEditingChange(false)} disabled={saving}>Cancel</button>
      </div>
    </form>
  )
}

function fromApp(a: App): UpdateAppBody {
  return {
    branch: a.branch,
    runtime: a.runtime,
    installCmd: a.installCmd,
    buildCmd: a.buildCmd,
    startCmd: a.startCmd,
    port: a.port,
  }
}
