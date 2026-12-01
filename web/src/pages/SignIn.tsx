import { useState } from 'react'
import { auth, ApiError, type AuthStatus } from '../api'
import { Logo } from '../components/Logo'
import InsecureBanner from '../components/InsecureBanner'

// The sign-in screen for the single owner password. The very first visit, when
// no password exists yet, asks to choose one instead.
export default function SignIn({ status, onDone }: { status: AuthStatus; onDone: () => void }) {
  const first = !status.configured
  const [password, setPassword] = useState('')
  const [again, setAgain] = useState('')
  const [code, setCode] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    setError('')
    if (first) {
      if (password.length < 12) return setError('Use at least 12 characters.')
      if (password !== again) return setError('The two passwords differ.')
    }
    setBusy(true)
    try {
      if (first) await auth.setup(password, code.trim() || undefined)
      else await auth.login(password)
      onDone()
    } catch (err) {
      setError(err instanceof ApiError ? err.message : (err as Error).message)
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="signin">
      <form className="panel signin-card" onSubmit={submit}>
        <Logo />
        <InsecureBanner />
        <h3>{first ? 'Choose a password' : 'Sign in'}</h3>
        <p className="muted">
          {first
            ? 'This password protects the whole console, including the terminal. You can also set or reset it on the server with `deployhelperd passwd`.'
            : 'Enter the owner password for this server.'}
        </p>
        <label>
          Password
          <input
            type="password"
            autoFocus
            autoComplete={first ? 'new-password' : 'current-password'}
            value={password}
            onChange={(e) => setPassword(e.target.value)}
          />
        </label>
        {first && (
          <label>
            Repeat it
            <input type="password" autoComplete="new-password" value={again} onChange={(e) => setAgain(e.target.value)} />
          </label>
        )}
        {first && status.needsSetupCode && (
          <label>
            Setup code
            <input value={code} onChange={(e) => setCode(e.target.value)} placeholder="from the agent's log" />
            <span className="hint">
              The panel is reachable from other machines, so the first password needs the code the agent printed:
              <code> journalctl -u deployhelper-agent | grep &quot;setup code&quot;</code>
            </span>
          </label>
        )}
        {error && <p className="error">{error}</p>}
        <button type="submit" disabled={busy || !password}>
          {busy ? 'One moment…' : first ? 'Set password' : 'Sign in'}
        </button>
      </form>
    </div>
  )
}
