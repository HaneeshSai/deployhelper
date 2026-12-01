import { useCallback, useEffect, useState, type FormEvent } from 'react'
import { folders } from '../api'
import type { DirListing } from '../types'

// Browses folders on the server and returns the one you pick. It only lists
// folders, never files, and can create a new one on the spot.
export default function FolderPicker({
  title = 'Choose a folder',
  start,
  onPick,
  onClose,
}: {
  title?: string
  start?: string
  onPick: (path: string) => void
  onClose: () => void
}) {
  const [listing, setListing] = useState<DirListing | null>(null)
  const [typed, setTyped] = useState(start ?? '')
  const [hidden, setHidden] = useState(false)
  const [error, setError] = useState('')
  const [newName, setNewName] = useState('')
  const [busy, setBusy] = useState(false)

  const open = useCallback(
    async (path?: string, showHidden = hidden) => {
      setError('')
      try {
        const l = await folders.list(path, showHidden)
        setListing(l)
        setTyped(l.path)
      } catch (err) {
        setError((err as Error).message)
      }
    },
    [hidden],
  )

  useEffect(() => {
    open(start || undefined)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && onClose()
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onClose])

  async function create(e: FormEvent) {
    e.preventDefault()
    if (!listing || !newName.trim()) return
    setBusy(true)
    setError('')
    try {
      const made = await folders.mkdir(listing.path, newName.trim())
      setNewName('')
      await open(made.path)
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setBusy(false)
    }
  }

  const crumbs = listing ? listing.path.split('/').filter(Boolean) : []

  return (
    <div className="modal-overlay" onClick={onClose}>
      <div className="modal folder-picker" onClick={(e) => e.stopPropagation()}>
        <h3>{title}</h3>
        <form
          className="row"
          onSubmit={(e) => {
            e.preventDefault()
            open(typed)
          }}
        >
          <input value={typed} onChange={(e) => setTyped(e.target.value)} placeholder="/srv" spellCheck={false} />
          <button type="submit" className="ghost">Go</button>
        </form>
        {listing && (
          <div className="crumbs">
            <button type="button" className="link" onClick={() => open('/')}>/</button>
            {crumbs.map((c, i) => (
              <span key={i}>
                <button type="button" className="link" onClick={() => open('/' + crumbs.slice(0, i + 1).join('/'))}>
                  {c}
                </button>
                {i < crumbs.length - 1 && ' / '}
              </span>
            ))}
          </div>
        )}
        <div className="folder-list">
          {listing?.parent && (
            <button type="button" className="folder-item" onClick={() => open(listing.parent)}>
              ↑ ..
            </button>
          )}
          {listing?.dirs.map((d) => (
            <button type="button" key={d.path} className="folder-item" onClick={() => open(d.path)}>
              📁 {d.name}
            </button>
          ))}
          {listing && listing.dirs.length === 0 && <p className="muted folder-empty">No sub-folders here.</p>}
        </div>
        <label className="check">
          <input
            type="checkbox"
            checked={hidden}
            onChange={(e) => {
              setHidden(e.target.checked)
              open(listing?.path, e.target.checked)
            }}
          />{' '}
          show hidden folders
        </label>
        <form className="row" onSubmit={create}>
          <input value={newName} onChange={(e) => setNewName(e.target.value)} placeholder="new folder name" disabled={!listing?.writable} />
          <button type="submit" className="ghost" disabled={busy || !newName.trim() || !listing?.writable}>
            Create here
          </button>
        </form>
        {listing && !listing.writable && (
          <p className="muted">The agent can't write in this folder, so it can't create anything here.</p>
        )}
        {error && <p className="error">{error}</p>}
        <div className="button-row" style={{ marginBottom: 0 }}>
          <button type="button" disabled={!listing} onClick={() => listing && onPick(listing.path)}>
            Use this folder
          </button>
          <button type="button" className="ghost" onClick={onClose}>
            Cancel
          </button>
        </div>
      </div>
    </div>
  )
}
