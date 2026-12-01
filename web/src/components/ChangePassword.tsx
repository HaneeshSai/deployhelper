import { useState } from 'react'
import { auth, ApiError } from '../api'

export default function ChangePassword({ onClose }: { onClose: () => void }) {
  const [current, setCurrent] = useState('')
  const [next, setNext] = useState('')
  const [again, setAgain] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [done, setDone] = useState(false)

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    setError('')
    if (next.length < 12) return setError('Use at least 12 characters.')
    if (next !== again) return setError('The two new passwords differ.')
    setBusy(true)
    try {
      await auth.changePassword(current, next)
      setDone(true)
    } catch (err) {
      setError(err instanceof ApiError ? err.message : (err as Error).message)
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="modal-overlay" onClick={onClose}>
      <form className="modal" onClick={(e) => e.stopPropagation()} onSubmit={submit}>
        <h3>Change password</h3>
        {done ? (
          <>
            <p className="muted">Password changed. Every other browser has been signed out.</p>
            <button type="button" onClick={onClose}>Close</button>
          </>
        ) : (
          <>
            <label>
              Current password
              <input type="password" autoFocus autoComplete="current-password" value={current} onChange={(e) => setCurrent(e.target.value)} />
            </label>
            <label>
              New password
              <input type="password" autoComplete="new-password" value={next} onChange={(e) => setNext(e.target.value)} />
            </label>
            <label>
              Repeat the new one
              <input type="password" autoComplete="new-password" value={again} onChange={(e) => setAgain(e.target.value)} />
            </label>
            {error && <p className="error">{error}</p>}
            <div className="row">
              <button type="submit" disabled={busy || !current || !next}>{busy ? 'Saving…' : 'Change password'}</button>
              <button type="button" className="ghost" onClick={onClose}>Cancel</button>
            </div>
          </>
        )}
      </form>
    </div>
  )
}
