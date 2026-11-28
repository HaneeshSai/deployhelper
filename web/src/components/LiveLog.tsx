import { useEffect, useMemo, useRef, useState } from 'react'
import { logWsUrl } from '../api'
import type { WsLine } from '../types'

const MAX_LINES = 5000
type Status = 'connecting' | 'live' | 'closed'

function levelOf(text: string): string {
  if (/\b(error|fatal|panic|crit(ical)?|exception|traceback|failed)\b/i.test(text)) return 'log-err'
  if (/\bwarn(ing)?\b/i.test(text)) return 'log-warn'
  return ''
}

// Follows a service's journal live over a WebSocket.
export default function LiveLog({ source }: { source: string }) {
  const [lines, setLines] = useState<WsLine[]>([])
  const [status, setStatus] = useState<Status>('connecting')
  const [follow, setFollow] = useState(true)
  const [filter, setFilter] = useState('')
  const [attempt, setAttempt] = useState(0)
  const boxRef = useRef<HTMLDivElement>(null)

  useEffect(() => {
    let disposed = false
    setLines([])
    setStatus('connecting')
    const ws = new WebSocket(logWsUrl(source))
    ws.onopen = () => setStatus('live')
    ws.onmessage = (ev) => {
      const line: WsLine = JSON.parse(ev.data)
      setLines((prev) => (prev.length >= MAX_LINES ? [...prev.slice(prev.length - MAX_LINES + 1), line] : [...prev, line]))
    }
    ws.onclose = () => !disposed && setStatus('closed')
    return () => {
      disposed = true
      ws.close()
    }
  }, [source, attempt])

  const shown = useMemo(() => {
    const q = filter.trim().toLowerCase()
    return q ? lines.filter((l) => l.text.toLowerCase().includes(q)) : lines
  }, [lines, filter])

  useEffect(() => {
    if (follow) boxRef.current?.scrollTo({ top: boxRef.current.scrollHeight })
  }, [shown, follow])

  function download() {
    const blob = new Blob([lines.map((l) => l.text).join('\n') + '\n'], { type: 'text/plain' })
    const a = document.createElement('a')
    a.href = URL.createObjectURL(blob)
    a.download = `${source.replace(/[^a-z0-9]+/gi, '-')}.log`
    a.click()
    URL.revokeObjectURL(a.href)
  }

  return (
    <div className="log-stream">
      <div className="log-stream-header">
        <span className={`dot ${status === 'live' ? 'dot-live' : 'dot-done'}`} />
        {status === 'live' ? 'live' : status === 'connecting' ? 'connecting…' : 'disconnected'}
        <input
          className="log-filter"
          value={filter}
          onChange={(e) => setFilter(e.target.value)}
          placeholder="Filter lines…"
          aria-label="Filter log lines"
        />
        <label className="log-follow">
          <input type="checkbox" checked={follow} onChange={(e) => setFollow(e.target.checked)} /> Follow
        </label>
        <button className="ghost" onClick={() => setLines([])}>Clear</button>
        <button className="ghost" onClick={download} disabled={lines.length === 0}>Download</button>
        {status === 'closed' && (
          <button className="ghost" onClick={() => setAttempt((a) => a + 1)}>Reconnect</button>
        )}
      </div>
      <div className="log-box tall" ref={boxRef}>
        {shown.map((l, i) => (
          <div key={i} className={`log-line ${l.stream === 'system' ? 'log-system' : levelOf(l.text)}`}>
            {l.text}
          </div>
        ))}
        {shown.length === 0 && (
          <div className="log-line log-system">
            {lines.length === 0 ? 'Waiting for log lines…' : 'No lines match the filter.'}
          </div>
        )}
      </div>
      {filter && (
        <div className="log-stream-header" style={{ borderTop: '1px solid var(--border)', borderBottom: 'none' }}>
          {shown.length} of {lines.length} lines
        </div>
      )}
    </div>
  )
}
