import { useEffect, useState, type FormEvent } from 'react'

// Asks for the user's sudo password for one action. The password is sent with
// that single request; the agent never stores or logs it.
export default function SudoPrompt({
  title,
  onSubmit,
  onCancel,
}: {
  title: string
  onSubmit: (password: string) => Promise<void>
  onCancel: () => void
}) {
  const [password, setPassword] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && onCancel()
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onCancel])

  async function submit(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      await onSubmit(password)
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setPassword('')
      setBusy(false)
    }
  }

  return (
    <div className="modal-overlay" onClick={onCancel}>
      <form className="modal" onClick={(e) => e.stopPropagation()} onSubmit={submit}>
        <h3>{title}</h3>
        <p className="muted">
          This needs root and the agent isn't running as root, so it will use <code>sudo</code>. Enter
          your password for this action. It's sent once and never stored or logged.
        </p>
        <input
          type="password"
          value={password}
          onChange={(e) => setPassword(e.target.value)}
          placeholder="sudo password"
          autoComplete="off"
          autoFocus
          required
        />
        {error && <p className="error" style={{ margin: '8px 0 0' }}>{error}</p>}
        <div className="button-row" style={{ marginBottom: 0 }}>
          <button type="submit" disabled={busy || !password}>
            {busy ? 'Working…' : 'Continue'}
          </button>
          <button type="button" className="ghost" onClick={onCancel}>
            Cancel
          </button>
        </div>
      </form>
    </div>
  )
}
