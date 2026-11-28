import { useEffect, useState } from 'react'
import type { App } from '../types'

// Confirms a delete and asks whether to remove the code folder too. Only a
// folder deployhelper created can be removed; one the user chose is left alone.
export default function DeleteAppDialog({
  app,
  managedFolder,
  onConfirm,
  onCancel,
}: {
  app: App
  managedFolder: boolean
  onConfirm: (deleteFiles: boolean) => void
  onCancel: () => void
}) {
  const [deleteFiles, setDeleteFiles] = useState(managedFolder)

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && onCancel()
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onCancel])

  return (
    <div className="modal-overlay" onClick={onCancel}>
      <div className="modal" onClick={(e) => e.stopPropagation()}>
        <h3>Delete {app.name}?</h3>
        <p className="muted">
          This stops and removes its service{app.site.mode !== '' ? ', takes its domain out of Caddy' : ''} and deletes its
          deploy key, environment variables and history. Your repository on GitHub is not touched.
        </p>
        {managedFolder ? (
          <label style={{ display: 'flex', gap: 8, alignItems: 'flex-start', fontSize: 13 }}>
            <input
              type="checkbox"
              style={{ width: 'auto', marginTop: 3 }}
              checked={deleteFiles}
              onChange={(e) => setDeleteFiles(e.target.checked)}
            />
            <span>
              Also delete the code on the server
              <br />
              <code>{app.workdir}</code>
            </span>
          </label>
        ) : (
          <p className="muted">
            The code in <code>{app.workdir}</code> is a folder you chose, so it is left in place.
          </p>
        )}
        <div className="button-row" style={{ marginBottom: 0 }}>
          <button className="danger" onClick={() => onConfirm(managedFolder && deleteFiles)}>
            Delete app
          </button>
          <button className="ghost" onClick={onCancel}>Cancel</button>
        </div>
      </div>
    </div>
  )
}
