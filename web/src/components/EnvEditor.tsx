import { useEffect, useState } from 'react'
import { api } from '../api'

type Row = { key: string; value: string }

// One value from a .env line, read the way dotenv and node --env-file read it: a quoted value is
// what is inside the quotes (a comment after the closing quote is dropped), and an unquoted
// value ends where a comment starts, so `SMS_PROVIDER=mock   # mock | msg91` is just "mock".
// A # with no space before it stays part of the value (pa#ss), and `KEY=   # note` is empty.
export function dotenvValue(rest: string): string {
  const v = rest.trim()
  const quoted = /^(["'`])([\s\S]*?)\1(\s+#.*)?\s*$/.exec(v)
  if (quoted) {
    return quoted[1] === '"' ? quoted[2].replace(/\\n/g, '\n') : quoted[2]
  }
  if (v.startsWith('#')) return ''
  return v.replace(/\s+#.*$/, '').trim()
}

// Turns pasted .env text into rows: KEY=value lines, quotes and comments stripped.
export function parseDotenv(text: string): Row[] {
  const rows: Row[] = []
  for (const raw of text.split(/\r?\n/)) {
    const line = raw.trim().replace(/^export\s+/, '')
    if (!line || line.startsWith('#')) continue
    const eq = line.indexOf('=')
    if (eq < 1) continue
    rows.push({ key: line.slice(0, eq).trim(), value: dotenvValue(line.slice(eq + 1)) })
  }
  return rows
}

export default function EnvEditor({
  appId,
  isStatic,
  onSaveAndDeploy,
}: {
  appId: string
  isStatic: boolean
  onSaveAndDeploy: () => void
}) {
  const [rows, setRows] = useState<Row[]>([])
  const [reveal, setReveal] = useState(false)
  const [paste, setPaste] = useState(false)
  const [pasted, setPasted] = useState('')
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')

  useEffect(() => {
    api.getEnv(appId).then((r) => {
      const list = Object.entries(r.env).map(([key, value]) => ({ key, value }))
      setRows(list)
    })
  }, [appId])

  const update = (i: number, patch: Partial<Row>) =>
    setRows((rs) => rs.map((r, j) => (j === i ? { ...r, ...patch } : r)))

  async function save(thenDeploy: boolean) {
    setSaving(true)
    setError('')
    setNotice('')
    const env: Record<string, string> = {}
    for (const r of rows) {
      if (r.key.trim()) env[r.key.trim()] = r.value
    }
    try {
      await api.putEnv(appId, env)
      setNotice('Saved.')
      if (thenDeploy) onSaveAndDeploy()
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setSaving(false)
    }
  }

  function addPasted() {
    const parsed = parseDotenv(pasted)
    setRows((rs) => {
      const merged = [...rs]
      for (const p of parsed) {
        const at = merged.findIndex((m) => m.key === p.key)
        if (at >= 0) merged[at] = p
        else merged.push(p)
      }
      return merged
    })
    setPasted('')
    setPaste(false)
  }

  return (
    <div className="panel">
      <p className="muted" style={{ marginTop: 0 }}>
        {isStatic
          ? 'These are available while the site builds, so a frontend can read its backend address, for example VITE_API_URL=https://api.example.com. Redeploy after changing them.'
          : 'Available to the app when it runs and while it builds. Restart the service after changing them, and redeploy if the build uses them.'}
      </p>

      {rows.length > 0 && (
        <table className="tool-table" style={{ marginTop: 0 }}>
          <thead>
            <tr><th>Name</th><th>Value</th><th></th></tr>
          </thead>
          <tbody>
            {rows.map((r, i) => (
              <tr key={i}>
                <td><input value={r.key} onChange={(e) => update(i, { key: e.target.value })} placeholder="NAME" style={{ fontFamily: 'var(--font-mono)' }} /></td>
                <td><input type={reveal ? 'text' : 'password'} value={r.value} onChange={(e) => update(i, { value: e.target.value })} autoComplete="off" style={{ fontFamily: 'var(--font-mono)' }} /></td>
                <td className="actions"><button className="ghost" onClick={() => setRows((rs) => rs.filter((_, j) => j !== i))}>✕</button></td>
              </tr>
            ))}
          </tbody>
        </table>
      )}

      {paste && (
        <div style={{ marginTop: 10 }}>
          <textarea
            value={pasted}
            onChange={(e) => setPasted(e.target.value)}
            rows={6}
            placeholder={'VITE_API_URL=https://api.example.com\nDATABASE_URL="postgres://…"'}
            style={{ fontFamily: 'var(--font-mono)' }}
          />
          <div className="button-row" style={{ margin: '8px 0 0' }}>
            <button onClick={addPasted} disabled={!pasted.trim()}>Add these</button>
            <button className="ghost" onClick={() => setPaste(false)}>Cancel</button>
          </div>
        </div>
      )}

      <div className="button-row" style={{ marginBottom: 0 }}>
        <button className="ghost" onClick={() => setRows((rs) => [...rs, { key: '', value: '' }])}>+ Add variable</button>
        <button className="ghost" onClick={() => setPaste((p) => !p)}>Paste a .env file</button>
        <button className="ghost" onClick={() => setReveal((v) => !v)}>{reveal ? 'Hide values' : 'Show values'}</button>
      </div>
      <div className="button-row" style={{ marginBottom: 0 }}>
        <button onClick={() => save(false)} disabled={saving}>Save</button>
        <button className="ghost" onClick={() => save(true)} disabled={saving}>Save and deploy</button>
      </div>
      {error && <p className="error" style={{ marginTop: 10 }}>{error}</p>}
      {notice && <p className="muted" style={{ marginTop: 10 }}>{notice}</p>}
    </div>
  )
}
