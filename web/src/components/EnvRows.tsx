import { useState } from 'react'
import type { EnvVar } from '../types'
import { parseDotenv } from './EnvEditor'

// Edits environment variables as key/value rows, with "Paste .env" for a whole file at once
// (comments and quotes are handled the way dotenv reads them).
export default function EnvRows({
  value,
  onChange,
  hint,
}: {
  value: EnvVar[]
  onChange: (v: EnvVar[]) => void
  hint?: string
}) {
  const [pasting, setPasting] = useState(false)
  const [text, setText] = useState('')

  function set(i: number, patch: Partial<EnvVar>) {
    onChange(value.map((r, j) => (j === i ? { ...r, ...patch } : r)))
  }

  function applyPaste() {
    const rows = parseDotenv(text)
    const merged = [...value]
    for (const r of rows) {
      const i = merged.findIndex((m) => m.key === r.key)
      if (i >= 0) merged[i] = r
      else merged.push(r)
    }
    onChange(merged)
    setText('')
    setPasting(false)
  }

  return (
    <div className="env-rows">
      {value.length === 0 && !pasting && <span className="hint">{hint ?? 'No variables yet.'}</span>}
      {value.map((r, i) => (
        <div className="env-row" key={i}>
          <input value={r.key} placeholder="NAME" spellCheck={false} onChange={(e) => set(i, { key: e.target.value.trim() })} />
          <input value={r.value} placeholder="value" spellCheck={false} onChange={(e) => set(i, { value: e.target.value })} />
          <button type="button" className="quiet" aria-label={`Remove ${r.key}`} onClick={() => onChange(value.filter((_, j) => j !== i))}>
            ✕
          </button>
        </div>
      ))}
      {pasting && (
        <div className="stack">
          <textarea rows={6} value={text} onChange={(e) => setText(e.target.value)} placeholder={'API_URL=https://api.example.com\nSECRET=…'} autoFocus />
          <div className="row" style={{ margin: 0 }}>
            <button type="button" onClick={applyPaste} disabled={!text.trim()}>
              Add these
            </button>
            <button type="button" className="quiet" onClick={() => setPasting(false)}>
              Cancel
            </button>
          </div>
        </div>
      )}
      {!pasting && (
        <div className="row" style={{ margin: 0 }}>
          <button type="button" className="ghost" onClick={() => onChange([...value, { key: '', value: '' }])}>
            + Variable
          </button>
          <button type="button" className="quiet" onClick={() => setPasting(true)}>
            Paste .env
          </button>
        </div>
      )}
    </div>
  )
}

export const toEnvMap = (rows: EnvVar[]) =>
  Object.fromEntries(rows.filter((r) => r.key.trim() !== '').map((r) => [r.key.trim(), r.value]))
