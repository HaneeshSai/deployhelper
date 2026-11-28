import { useEffect, useState } from 'react'
import { api } from '../api'
import LiveLog from '../components/LiveLog'

export default function Logs() {
  const [sources, setSources] = useState<{ id: string; label: string; kind: string }[]>([])
  const [source, setSource] = useState('agent')

  useEffect(() => {
    api.logSources().then((s) => {
      setSources(s)
      setSource((cur) => (s.some((x) => x.id === cur) ? cur : (s[0]?.id ?? 'agent')))
    })
  }, [])

  const apps = sources.filter((s) => s.kind === 'app')
  const services = sources.filter((s) => s.kind === 'service')

  return (
    <div>
      <h1>Logs</h1>
      <p className="muted">
        Live output from your apps and the services on this server, straight from the system journal.
      </p>
      <div className="row">
        <select value={source} onChange={(e) => setSource(e.target.value)} style={{ maxWidth: 320 }}>
          {apps.length > 0 && (
            <optgroup label="Apps">
              {apps.map((s) => (
                <option key={s.id} value={s.id}>{s.label}</option>
              ))}
            </optgroup>
          )}
          <optgroup label="Services">
            {services.map((s) => (
              <option key={s.id} value={s.id}>{s.label}</option>
            ))}
          </optgroup>
        </select>
      </div>
      <LiveLog key={source} source={source} />
      <p className="hint" style={{ marginTop: 8 }}>
        Nothing showing? The service may not be running yet, or the agent may not be allowed to read
        the system journal (it can when running as root, as on a server).
      </p>
    </div>
  )
}
