import { useCallback, useEffect, useState } from 'react'
import { api } from '../api'
import type { CheckResult } from '../types'
import LiveLog from './LiveLog'

const ICON: Record<CheckResult['status'], string> = { ok: '✓', warn: '!', fail: '✕', skip: '–' }

// Runs the app's health checks and, when the service or its port is down,
// shows the live logs so the reason is right there.
export default function HealthPanel({ appId, refreshKey }: { appId: string; refreshKey: number }) {
  const [checks, setChecks] = useState<CheckResult[] | null>(null)
  const [showLogs, setShowLogs] = useState(false)
  const [running, setRunning] = useState(false)
  const [error, setError] = useState('')

  const run = useCallback(async () => {
    setRunning(true)
    setError('')
    try {
      const res = await api.runChecks(appId)
      setChecks(res.checks)
      setShowLogs(res.showLogs)
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setRunning(false)
    }
  }, [appId])

  useEffect(() => {
    run()
  }, [run, refreshKey])

  const worst = checks?.some((c) => c.status === 'fail')
    ? 'fail'
    : checks?.some((c) => c.status === 'warn')
      ? 'warn'
      : 'ok'

  return (
    <div className="panel">
      <div className="row-between">
        <p style={{ margin: 0 }}>
          {checks && (
            <span className={`badge ${worst === 'ok' ? 'badge-ok' : worst === 'warn' ? 'badge-missing' : 'badge-error'}`}>
              {worst === 'ok' ? 'healthy' : worst === 'warn' ? 'needs attention' : 'problem found'}
            </span>
          )}
        </p>
        <button className="ghost" onClick={run} disabled={running}>
          {running ? 'Checking…' : 'Check now'}
        </button>
      </div>
      {error && <p className="error">{error}</p>}

      {checks && (
        <ul className="checks">
          {checks.map((c) => (
            <li key={c.id} className={`check-row check-${c.status}`}>
              <span className="check-icon">{ICON[c.status]}</span>
              <div>
                <div className="check-label">{c.label}</div>
                <div className="check-msg">{c.message}</div>
              </div>
            </li>
          ))}
        </ul>
      )}

      {showLogs && (
        <div style={{ marginTop: 12 }}>
          <p className="callout" style={{ marginTop: 0 }}>
            The app isn't answering, so here are its latest logs. The last lines usually say why.
          </p>
          <LiveLog source={`app:${appId}`} />
        </div>
      )}
    </div>
  )
}
