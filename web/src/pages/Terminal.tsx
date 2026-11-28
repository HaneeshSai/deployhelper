import { useEffect, useRef, useState } from 'react'
import { Terminal } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'
import { termWsUrl } from '../api'

type Status = 'connecting' | 'open' | 'closed'

export default function TerminalPage() {
  const boxRef = useRef<HTMLDivElement>(null)
  const [attempt, setAttempt] = useState(0)
  const [status, setStatus] = useState<Status>('connecting')

  useEffect(() => {
    const el = boxRef.current
    if (!el) return

    let disposed = false
    let opened = false
    setStatus('connecting')

    const term = new Terminal({
      fontFamily: "'JetBrains Mono', ui-monospace, monospace",
      fontSize: 13,
      cursorBlink: true,
      theme: {
        background: '#0d1117',
        foreground: '#e6edf3',
        cursor: '#e6edf3',
        selectionBackground: 'rgba(79, 70, 229, 0.4)',
      },
    })
    const fit = new FitAddon()
    term.loadAddon(fit)
    term.open(el)
    fit.fit()

    const ws = new WebSocket(termWsUrl())
    ws.binaryType = 'arraybuffer'
    const send = (msg: object) => {
      if (ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify(msg))
    }

    ws.onopen = () => {
      opened = true
      setStatus('open')
      send({ t: 'r', c: term.cols, r: term.rows })
      term.focus()
    }
    ws.onmessage = (ev) => {
      term.write(typeof ev.data === 'string' ? ev.data : new Uint8Array(ev.data))
    }
    ws.onclose = () => {
      if (disposed) return
      setStatus('closed')
      term.write(
        opened
          ? '\r\n\x1b[90m[session ended]\x1b[0m\r\n'
          : '\r\n\x1b[90m[could not connect — are you still signed in?]\x1b[0m\r\n',
      )
    }

    const input = term.onData((d) => send({ t: 'i', d }))
    const resize = term.onResize(({ cols, rows }) => send({ t: 'r', c: cols, r: rows }))
    const observer = new ResizeObserver(() => fit.fit())
    observer.observe(el)

    return () => {
      disposed = true
      observer.disconnect()
      input.dispose()
      resize.dispose()
      ws.close()
      term.dispose()
    }
  }, [attempt])

  return (
    <div>
      <div className="row-between">
        <h1>Terminal</h1>
        <div className="row" style={{ margin: 0 }}>
          <span className={`badge ${status === 'open' ? 'badge-ok' : 'badge-missing'}`}>{status}</span>
          {status === 'closed' && (
            <button className="ghost" onClick={() => setAttempt((a) => a + 1)}>
              Reconnect
            </button>
          )}
        </div>
      </div>
      <p className="muted">
        A full shell on this server, running as the user the agent runs as (root on a standard
        install). Use it for anything the buttons don't cover.
      </p>
      <div className="terminal-box">
        <div className="terminal-inner" ref={boxRef} />
      </div>
    </div>
  )
}
