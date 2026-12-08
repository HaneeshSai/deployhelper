import { useEffect, useRef, useState, type ReactNode } from 'react'
import { wsUrl } from '../api'
import type { WsLine } from '../types'

export default function LogStream({
  jobId,
  onDone,
  children,
}: {
  jobId: string
  onDone?: () => void
  // Rendered under the log, given its lines, so a page can offer a fix next to an error.
  children?: (lines: WsLine[], finished: boolean) => ReactNode
}) {
  const [lines, setLines] = useState<WsLine[]>([])
  const [finished, setFinished] = useState(false)
  const boxRef = useRef<HTMLDivElement>(null)

  useEffect(() => {
    setLines([])
    setFinished(false)
    const ws = new WebSocket(wsUrl(jobId))
    ws.onmessage = (ev) => {
      const line: WsLine = JSON.parse(ev.data)
      setLines((prev) => [...prev, line])
      if (line.done) {
        setFinished(true)
        onDone?.()
      }
    }
    ws.onerror = () => setFinished(true)
    return () => ws.close()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [jobId])

  useEffect(() => {
    boxRef.current?.scrollTo({ top: boxRef.current.scrollHeight })
  }, [lines])

  return (
    <div className="log-stream">
      <div className="log-stream-header">
        <span className={`dot ${finished ? 'dot-done' : 'dot-live'}`} />
        {finished ? 'finished' : 'streaming…'}
        <code className="job-id">{jobId}</code>
      </div>
      <div className="log-box" ref={boxRef}>
        {lines.map((l, i) => (
          <div key={i} className={`log-line log-${l.stream}`}>
            {l.text}
          </div>
        ))}
        {lines.length === 0 && <div className="log-line log-system">waiting for output…</div>}
      </div>
      {children?.(lines, finished)}
    </div>
  )
}
