import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { api } from '../api'
import { fmtBytes, fmtRate, fmtUptime } from '../format'
import type { AppMetric, MetricSample } from '../types'
import Spark from '../components/Spark'

const MAX_POINTS = 720

const stateBadge = (state: string) =>
  state === 'active' ? 'badge-ok' : state === 'failed' ? 'badge-error' : 'badge-missing'

function Card({ label, value, sub, children }: { label: string; value: string; sub?: string; children?: React.ReactNode }) {
  return (
    <div className="stat-card">
      <div className="stat-label">{label}</div>
      <div className="stat-value">{value}</div>
      {sub && <div className="stat-sub">{sub}</div>}
      {children}
    </div>
  )
}

export default function Metrics() {
  const [history, setHistory] = useState<MetricSample[]>([])
  const [apps, setApps] = useState<AppMetric[]>([])
  const [cpus, setCpus] = useState(1)
  const [host, setHost] = useState('')
  const [error, setError] = useState('')

  useEffect(() => {
    let stop = false
    let timer: number | undefined

    async function tick(first: boolean) {
      try {
        const r = await api.metrics(first)
        if (stop) return
        setCpus(r.cpus)
        setHost(r.hostname)
        setApps(r.apps)
        setError('')
        setHistory((prev) => {
          const base = first && r.history ? r.history : prev
          const last = base[base.length - 1]
          const next = last && last.t >= r.current.t ? base : [...base, r.current]
          return next.slice(-MAX_POINTS)
        })
        timer = window.setTimeout(() => tick(false), r.interval * 1000)
      } catch (err) {
        if (stop) return
        setError((err as Error).message)
        timer = window.setTimeout(() => tick(false), 10000)
      }
    }
    tick(true)
    return () => {
      stop = true
      window.clearTimeout(timer)
    }
  }, [])

  const cur = history[history.length - 1]
  if (!cur) return <p className="muted">{error || 'collecting metrics…'}</p>

  const memPct = cur.memTotal ? (cur.memUsed / cur.memTotal) * 100 : 0
  const diskPct = cur.diskTotal ? (cur.diskUsed / cur.diskTotal) * 100 : 0
  const hot = (pct: number) => (pct >= 90 ? 'hot' : pct >= 75 ? 'warm' : '')

  return (
    <div>
      <h1>Metrics</h1>
      <p className="muted">
        {host && `${host} · `}{cpus} core{cpus === 1 ? '' : 's'} · up {fmtUptime(cur.uptime)} · updates every few seconds,
        showing the last hour
      </p>
      {error && <p className="error">{error}</p>}

      <div className="stat-grid">
        <Card label="CPU" value={`${cur.cpu.toFixed(0)}%`} sub={`load ${cur.load1.toFixed(2)} · ${cur.load5.toFixed(2)} · ${cur.load15.toFixed(2)}`}>
          <Spark max={100} series={[{ values: history.map((s) => s.cpu), color: '#4f46e5' }]} />
        </Card>
        <Card
          label="Memory"
          value={`${memPct.toFixed(0)}%`}
          sub={`${fmtBytes(cur.memUsed)} of ${fmtBytes(cur.memTotal)}${cur.swapTotal ? ` · swap ${fmtBytes(cur.swapUsed)}` : ''}`}
        >
          <Spark max={100} series={[{ values: history.map((s) => (s.memTotal ? (s.memUsed / s.memTotal) * 100 : 0)), color: '#16a34a' }]} />
        </Card>
        <Card label="Network" value={`↓ ${fmtRate(cur.netRx)}`} sub={`↑ ${fmtRate(cur.netTx)}`}>
          <Spark
            series={[
              { values: history.map((s) => s.netRx), color: '#2563eb' },
              { values: history.map((s) => s.netTx), color: '#d97706' },
            ]}
          />
        </Card>
        <Card label="Disk" value={`${diskPct.toFixed(0)}%`} sub={`${fmtBytes(cur.diskUsed)} of ${fmtBytes(cur.diskTotal)} on /`}>
          <div className="bar"><div className={`bar-fill ${hot(diskPct)}`} style={{ width: `${Math.min(100, diskPct)}%` }} /></div>
        </Card>
      </div>

      <h2>Apps</h2>
      {apps.length === 0 ? (
        <p className="muted">No apps yet.</p>
      ) : (
        <table className="tool-table">
          <thead>
            <tr>
              <th>App</th>
              <th>Status</th>
              <th>Memory</th>
              <th title="100% is one full core, so a busy app can go above it">CPU (of one core)</th>
              <th title="Automatic restarts by systemd">Restarts</th>
              <th>Since</th>
            </tr>
          </thead>
          <tbody>
            {apps.map((a) => (
              <tr key={a.id}>
                <td>
                  <Link to={`/apps/${a.id}`} className="link">{a.name}</Link>
                  {a.port > 0 && <span className="tag">:{a.port}</span>}
                </td>
                <td>
                  <span className={`badge ${stateBadge(a.state)}`}>
                    {a.state === 'not-installed' ? 'no service yet' : a.state}
                  </span>
                </td>
                <td className="muted">{a.state === 'active' ? fmtBytes(a.memBytes) : '—'}</td>
                <td className="muted">{a.state === 'active' ? `${a.cpu.toFixed(1)}%` : '—'}</td>
                <td className="muted">{a.state === 'not-installed' ? '—' : a.restarts}</td>
                <td className="muted">{a.since || '—'}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  )
}
