import { useState } from 'react'
import type { App } from '../types'

// A first deploy into a folder that already has other files fails, because git only clones
// into an empty folder. Offered under that error: clone into a new folder inside it instead.
export const FOLDER_NOT_EMPTY = /isn't a git checkout, so the repository can't be cloned there|destination path '\.' already exists and is not an empty directory/

export default function FolderFix({ app, onMove }: { app: App; onMove: (workdir: string) => Promise<void> }) {
  const [dir, setDir] = useState(`${app.workdir.replace(/\/+$/, '')}/${app.name}`)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  async function go() {
    setBusy(true)
    setError('')
    try {
      await onMove(dir.trim())
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="callout" style={{ marginTop: '0.75rem' }}>
      <strong><code>{app.workdir}</code> already has other files in it,</strong> so the code can't be cloned there. Clone it into a
      new folder instead; it is created for you and nothing in <code>{app.workdir}</code> is touched.
      <div className="row" style={{ marginTop: '0.5rem', marginBottom: 0 }}>
        <input value={dir} onChange={(e) => setDir(e.target.value)} aria-label="New folder" spellCheck={false} />
        <button type="button" onClick={go} disabled={busy || !dir.trim()}>
          {busy ? 'Creating…' : 'Create folder and deploy'}
        </button>
      </div>
      {error && <p className="error">{error}</p>}
    </div>
  )
}
