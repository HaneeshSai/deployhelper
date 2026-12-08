import { useCallback, useEffect, useState } from 'react'
import { api } from '../api'
import type { App, SiteInfo, SiteMode } from '../types'
import CopyField from './CopyField'
import OptionCards from './OptionCards'
import SudoPrompt from './SudoPrompt'

const MODES: { value: SiteMode; title: string; desc: string }[] = [
  { value: '', title: 'Not published', desc: "No domain. It's only reachable on its own port on this server." },
  { value: 'proxy', title: 'Backend / API', desc: "Caddy forwards the domain to this app's port." },
  { value: 'static', title: 'Frontend (static files)', desc: 'Caddy serves the built files, like a Vite or React dist folder.' },
  {
    value: 'combined',
    title: 'Frontend + API on one domain',
    desc: 'Serves the built files and forwards an API path such as /api to a backend.',
  },
]

export default function SitePanel({
  app,
  isRoot,
  onChanged,
}: {
  app: App
  isRoot: boolean
  onChanged: () => void
}) {
  const [info, setInfo] = useState<SiteInfo | null>(null)
  const [others, setOthers] = useState<App[]>([])
  const [mode, setMode] = useState<SiteMode>('')
  const [domains, setDomains] = useState('')
  const [www, setWww] = useState(false)
  const [staticDir, setStaticDir] = useState('dist')
  const [spa, setSpa] = useState(true)
  const [apiPrefix, setApiPrefix] = useState('/api')
  const [apiTarget, setApiTarget] = useState('') // an app id, or "port"
  const [apiPort, setApiPort] = useState('')
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [saving, setSaving] = useState(false)
  const [askSudo, setAskSudo] = useState(false)

  const load = useCallback(async () => {
    try {
      const [i, all] = await Promise.all([api.getSite(app.id), api.listApps()])
      setInfo(i)
      setOthers(all.filter((a) => a.id !== app.id && a.port > 0))
      const s = i.site
      // A project part that isn't published yet starts on the shape that fits it.
      setMode(s.mode || (app.kind === 'frontend' ? 'static' : app.kind === 'backend' ? 'proxy' : ''))
      setDomains(s.domains.join('\n'))
      setWww(s.www)
      setStaticDir(s.staticDir || 'dist')
      setSpa(s.mode ? s.spa : true)
      setApiPrefix(s.apiPrefix || '/api')
      setApiTarget(s.apiApp || (s.apiPort ? 'port' : ''))
      setApiPort(s.apiPort ? String(s.apiPort) : '')
    } catch (err) {
      setError((err as Error).message)
    }
  }, [app.id, app.kind])

  useEffect(() => {
    load()
  }, [load])

  async function apply(password?: string) {
    const site = {
      mode,
      domains: domains.split(/[\s,]+/).filter(Boolean),
      www,
      staticDir,
      spa,
      apiPrefix,
      apiApp: apiTarget && apiTarget !== 'port' ? apiTarget : '',
      apiPort: apiTarget === 'port' ? Number(apiPort) || 0 : 0,
    }
    const res = await api.putSite(app.id, site, password)
    setInfo(res)
    setNotice(
      mode === ''
        ? 'Removed from the Caddyfile.'
        : res.applied?.changed
          ? `Saved to ${res.caddyfile} and Caddy was reloaded.`
          : 'Nothing changed.',
    )
    await load()
    onChanged()
  }

  function save() {
    setError('')
    setNotice('')
    if (isRoot) {
      setSaving(true)
      apply()
        .catch((err) => setError((err as Error).message))
        .finally(() => setSaving(false))
    } else {
      setAskSudo(true)
    }
  }

  if (!info) return error ? <p className="error">{error}</p> : null

  const isStaticish = mode === 'static' || mode === 'combined'
  const ip = info.serverIps[0]

  return (
    <div className="panel">
      {!info.caddyInstalled && (
        <p className="callout" style={{ marginTop: 0 }}>
          Caddy isn't installed on this server. Install it from the System page first.
        </p>
      )}
      <OptionCards name="siteMode" options={MODES} value={mode} onChange={setMode} />

      {mode !== '' && (
        <div className="form" style={{ marginTop: 14 }}>
          <label>
            Domains (one per line)
            <textarea
              value={domains}
              onChange={(e) => setDomains(e.target.value)}
              rows={2}
              placeholder={'app.example.com'}
              style={{ fontFamily: 'var(--font-mono)' }}
            />
          </label>
          <label className="check">
            <input type="checkbox" checked={www} onChange={(e) => setWww(e.target.checked)} />
            Also serve the www. version of each domain
          </label>

          {isStaticish && (
            <>
              <label>
                Folder the build produces
                <input value={staticDir} onChange={(e) => setStaticDir(e.target.value)} placeholder="dist" />
                <span className="hint">
                  Relative to the repository, for example <code>dist</code> or{' '}
                  <code>frontend/my-app/dist</code>. Files are served from {app.workdir}/{staticDir || '…'}
                </span>
              </label>
              <label className="check">
                <input type="checkbox" checked={spa} onChange={(e) => setSpa(e.target.checked)} />
                Single-page app (send unknown paths to index.html)
              </label>
            </>
          )}

          {mode === 'combined' && (
            <>
              <label>
                API path
                <input value={apiPrefix} onChange={(e) => setApiPrefix(e.target.value)} placeholder="/api" />
                <span className="hint">Requests to {apiPrefix || '/api'}/* go to the backend; everything else to the files.</span>
              </label>
              <label>
                Backend that serves the API
                <select value={apiTarget} onChange={(e) => setApiTarget(e.target.value)}>
                  <option value="">Choose…</option>
                  {others.map((o) => (
                    <option key={o.id} value={o.id}>
                      {o.name} (port {o.port})
                    </option>
                  ))}
                  <option value="port">Something else, by port…</option>
                </select>
              </label>
              {apiTarget === 'port' && (
                <label>
                  Backend port
                  <input type="number" value={apiPort} onChange={(e) => setApiPort(e.target.value)} placeholder="5000" />
                </label>
              )}
            </>
          )}
          {mode === 'proxy' && app.port < 1 && (
            <p className="error">This app has no port set, and a backend needs one.</p>
          )}
        </div>
      )}

      <div className="button-row" style={{ marginBottom: 0 }}>
        <button onClick={save} disabled={saving}>
          {saving ? 'Applying…' : mode === '' ? 'Remove from Caddy' : 'Save and apply'}
        </button>
      </div>
      <p className="hint" style={{ marginTop: 8 }}>
        deployhelper edits only the section of <code>{info.caddyfile}</code> between its own markers. Your other
        sites stay exactly as they are. Every change is checked with <code>caddy validate</code> first and is
        undone if Caddy refuses it.
      </p>
      {error && <p className="error">{error}</p>}
      {notice && <div className="access-result ok">{notice}</div>}

      {info.site.mode !== '' && info.domains.length > 0 && (
        <div style={{ marginTop: 18 }}>
          <h3 style={{ margin: '0 0 8px', fontSize: 13 }}>DNS records to add</h3>
          <p className="muted" style={{ marginTop: 0 }}>
            At your domain provider, add these records. Then press <b>Check now</b> below; it can take a few
            minutes to spread.
          </p>
          <table className="tool-table" style={{ marginTop: 0 }}>
            <thead>
              <tr><th>Type</th><th>Name</th><th>Value</th></tr>
            </thead>
            <tbody>
              {info.domains.map((d) => (
                <tr key={d}>
                  <td>A</td>
                  <td style={{ fontFamily: 'var(--font-mono)', fontSize: 12 }}>{d}</td>
                  <td style={{ fontFamily: 'var(--font-mono)', fontSize: 12 }}>{ip ?? 'this server\'s IP'}</td>
                </tr>
              ))}
            </tbody>
          </table>
          {ip && <div style={{ marginTop: 8 }}><CopyField label="Server IP" value={ip} /></div>}
          {info.preview && (
            <details style={{ marginTop: 8 }}>
              <summary className="muted" style={{ cursor: 'pointer' }}>The Caddy block for this app</summary>
              <pre className="log-box" style={{ marginTop: 8 }}>{info.preview}</pre>
            </details>
          )}
        </div>
      )}

      {askSudo && (
        <SudoPrompt
          title="Update the Caddyfile"
          onCancel={() => setAskSudo(false)}
          onSubmit={async (password) => {
            await apply(password)
            setAskSudo(false)
          }}
        />
      )}
    </div>
  )
}
