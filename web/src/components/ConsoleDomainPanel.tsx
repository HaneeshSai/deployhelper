import { useEffect, useState } from 'react'
import { api } from '../api'
import { useSudo } from './useSudo'

// The name to type in a DNS panel's "Name" box: the part in front of the zone,
// or @ for a bare domain (example.com, example.co.uk).
export function dnsName(domain: string): string {
  const parts = domain.split('.')
  const secondLevel = ['co', 'com', 'org', 'net', 'gov', 'ac', 'edu']
  if (parts.length <= 2 || (parts.length === 3 && secondLevel.includes(parts[1]))) return '@'
  return parts[0]
}

// Puts the console on a domain of its own, served over HTTPS by Caddy. The
// console keeps listening on this machine only; the password is what lets people
// in. Setting it adds one site to the Caddyfile and leaves yours alone.
export default function ConsoleDomainPanel() {
  const [saved, setSaved] = useState<string | null>(null)
  const [ips, setIps] = useState<string[]>([])
  const [domain, setDomain] = useState('')
  const [busy, setBusy] = useState(false)
  const [notice, setNotice] = useState('')
  const { act, error, prompt } = useSudo()

  useEffect(() => {
    api.getConsoleDomain().then((d) => {
      setSaved(d.domain)
      setDomain(d.domain)
      setIps(d.serverIps ?? [])
    })
  }, [])

  function save(value: string) {
    setBusy(true)
    setNotice('')
    void act(value ? 'Put the console on this domain' : 'Remove the console domain', async (pw) => {
      try {
        const res = await api.setConsoleDomain(value, pw)
        setSaved(res.domain)
        setDomain(res.domain)
        setNotice(
          res.domain
            ? 'Saved. Add the DNS record below if you haven’t; Caddy gets the HTTPS certificate on its own once it points here.'
            : 'Removed; the domain is out of Caddy.',
        )
      } finally {
        setBusy(false)
      }
    }).finally(() => setBusy(false))
  }

  if (saved === null) return null
  const dirty = domain.trim().toLowerCase() !== saved
  const shown = (saved || domain.trim().toLowerCase()).trim()
  const ip = ips[0] ?? 'this server’s IP'

  return (
    <div className="panel">
      <h3>Console domain</h3>
      <p className="muted">
        Open this console at its own HTTPS address, for example <code>devops.example.com</code>. Visitors see a password
        prompt and nothing else; the console still listens on this machine only, and Caddy serves it. It needs Caddy, and
        ports 80/443 must be Caddy's.
      </p>
      <div className="row">
        <input value={domain} onChange={(e) => setDomain(e.target.value)} placeholder="devops.example.com" spellCheck={false} />
        <button onClick={() => save(domain.trim().toLowerCase())} disabled={busy || !dirty}>
          {busy ? 'Saving…' : saved ? 'Save' : 'Set'}
        </button>
        {saved && (
          <button className="ghost" disabled={busy} onClick={() => save('')}>
            Remove
          </button>
        )}
      </div>
      {error && <p className="error">{error}</p>}
      {notice && <p className="muted">{notice}</p>}
      {saved && (
        <p>
          <a className="link" href={`https://${saved}`} target="_blank" rel="noreferrer">
            https://{saved}
          </a>
        </p>
      )}
      {shown && (
        <>
          <h4>DNS record to add</h4>
          <table className="kv">
            <tbody>
              <tr><th>Type</th><td>A</td></tr>
              <tr><th>Name</th><td><code>{dnsName(shown)}</code> <span className="muted">(or the full name <code>{shown}</code>, if your DNS panel wants it)</span></td></tr>
              <tr><th>Value</th><td><code>{ip}</code> <span className="muted">(this server)</span></td></tr>
              <tr><th>TTL</th><td>Auto, or 300</td></tr>
            </tbody>
          </table>
          <p className="muted">On Cloudflare, set the record to “DNS only” (grey cloud) so the certificate can be issued.</p>
        </>
      )}
      {prompt}
    </div>
  )
}
