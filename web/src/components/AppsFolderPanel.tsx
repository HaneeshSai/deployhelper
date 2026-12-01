import { useEffect, useState } from 'react'
import { folders } from '../api'
import type { AppsDir } from '../types'
import FolderPicker from './FolderPicker'

// Where new apps are checked out by default. Apps that already exist keep their
// folders; changing this only affects apps created afterwards.
export default function AppsFolderPanel() {
  const [info, setInfo] = useState<AppsDir | null>(null)
  const [picking, setPicking] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')

  useEffect(() => {
    folders.getAppsDir().then(setInfo).catch((e: Error) => setError(e.message))
  }, [])

  async function save(path: string) {
    setError('')
    setNotice('')
    try {
      const next = await folders.setAppsDir(path)
      setInfo(next)
      setNotice(path ? 'Saved. New apps will be placed here.' : 'Back to the default folder.')
    } catch (err) {
      setError((err as Error).message)
    }
  }

  if (!info) return error ? <p className="error">{error}</p> : null

  return (
    <div className="panel">
      <h3>Apps folder</h3>
      <p className="muted">
        New apps are checked out to <code>{info.path}/&lt;app name&gt;/repo</code>. You can also pick a different folder for a
        single app when you create it.
      </p>
      <div className="row">
        <input value={info.path} readOnly />
        <button onClick={() => setPicking(true)}>Change…</button>
        {info.custom && (
          <button className="ghost" onClick={() => save('')} title={`Go back to ${info.default}`}>
            Reset
          </button>
        )}
      </div>
      {error && <p className="error">{error}</p>}
      {notice && <p className="muted">{notice}</p>}
      {picking && (
        <FolderPicker
          title="Choose the apps folder"
          start={info.path}
          onClose={() => setPicking(false)}
          onPick={(p) => {
            setPicking(false)
            void save(p)
          }}
        />
      )}
    </div>
  )
}
