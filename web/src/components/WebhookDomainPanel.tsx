import { useEffect, useState } from 'react'
import { api, ApiError } from '../api'
import SudoPrompt from './SudoPrompt'

// Lets GitHub (or another git host) reach this agent's /webhooks/* endpoint
// without opening the whole panel. Setting a domain here adds one Caddy site
// that proxies straight to the agent; every other path on that domain is
// still refused by the agent's own loopback check.
export default function WebhookDomainPanel() {
  const [saved, setSaved] = useState<string | null>(null)
  const [domain, setDomain] = useState('')
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [sudo, setSudo] = useState<{ run: (password?: string) => Promise<void> } | null>(null)

  useEffect(() => {
    api.getWebhookDomain().then((d) => {
      setSaved(d.domain)
      setDomain(d.domain)
    })
  }, [])

  async function save(value: string) {
    setSaving(true)
    setError('')
    setNotice('')
    const finish = async (pw?: string) => {
      const res = await api.setWebhookDomain(value, pw)
      setSaved(res.domain)
      setDomain(res.domain)
      setNotice(res.domain ? 'saved; add DNS for it if you haven’t, then point your webhooks at it' : 'cleared; taken out of Caddy')
    }
    try {
      await finish()
    } catch (err) {
      if (err instanceof ApiError && err.code === 'needs_root') {
        setSudo({ run: finish })
      } else {
        setError((err as Error).message)
      }
    } finally {
      setSaving(false)
    }
  }

  if (saved === null) return null
  const dirty = domain.trim() !== saved

  return (
    <div className="panel">
      <h3>Webhook domain</h3>
      <p className="muted">
        The panel itself stays private, but GitHub still needs a public URL to send push events to.
        Point one domain at this server and deployhelper adds a Caddy site that proxies only{' '}
        <code>/webhooks/*</code> to the agent; nothing else on the domain answers.
      </p>
      <div className="row">
        <input
          value={domain}
          onChange={(e) => setDomain(e.target.value)}
          placeholder="deploy.example.com"
        />
        <button onClick={() => save(domain.trim())} disabled={saving || !dirty}>
          {saving ? 'Saving…' : saved ? 'Save' : 'Set'}
        </button>
        {saved && (
          <button className="ghost" disabled={saving} onClick={() => save('')}>
            Clear
          </button>
        )}
      </div>
      <span className="hint">Point an A record at this server's IP for that domain first.</span>
      {notice && <p className="muted">{notice}</p>}
      {error && <p className="error">{error}</p>}
      {sudo && (
        <SudoPrompt
          title="Update the webhook domain in Caddy"
          onCancel={() => setSudo(null)}
          onSubmit={async (password) => {
            await sudo.run(password)
            setSudo(null)
          }}
        />
      )}
    </div>
  )
}
