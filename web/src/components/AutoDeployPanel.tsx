import { useCallback, useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { api } from '../api'
import type { App, WebhookBase, WebhookDelivery } from '../types'
import CopyField from './CopyField'

function when(iso: string): string {
  const d = new Date(iso)
  return Number.isNaN(d.getTime()) ? iso : d.toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'medium' })
}

const RESULT_BADGE: Record<string, string> = { deployed: 'badge-ok', queued: 'badge-ok', ignored: 'badge-missing', rejected: 'badge-error' }

// Everything needed to deploy this app on every push: the address and secret to paste into
// GitHub, what a push will do, and what GitHub has actually sent (so "nothing happened" can
// be explained).
export default function AutoDeployPanel({ app }: { app: App }) {
  const [base, setBase] = useState<WebhookBase | null>(null)
  const [log, setLog] = useState<WebhookDelivery[] | null>(null)

  const loadLog = useCallback(() => {
    api.webhookLog(app.id).then(setLog).catch(() => setLog([]))
  }, [app.id])
  useEffect(() => {
    api.webhookBase().then(setBase).catch(() => {})
    loadLog()
    const t = setInterval(loadLog, 15000)
    return () => clearInterval(t)
  }, [loadLog])

  const backend = !!app.adoption?.serviceUnit || (app.startCmd !== '' && app.runtime !== 'static')
  const url = base?.url ? `${base.url}/webhooks/${app.id}` : `${window.location.protocol}//${window.location.host}/webhooks/${app.id}`
  const unit = app.adoption?.serviceUnit ?? `deployhelper-${app.name}`
  const hooksPage = app.repoUrl.match(/^(?:https:\/\/|git@)github\.com[/:]([^/]+\/[^/.]+?)(?:\.git)?$/)?.[1]

  return (
    <div>
      <p className="muted">
        On every push to <code>{app.branch}</code>, GitHub calls the address below. deployhelper checks the secret, pulls the latest code,
        {app.installCmd ? ' installs,' : ''}
        {app.buildCmd ? ' builds,' : ''}
        {backend ? <> restarts <code>{unit}</code> and checks it started.</> : app.adoption?.buildDir ? <> and checks <code>{app.adoption.buildDir}/index.html</code> exists.</> : ' and finishes.'}{' '}
        Pushes to other branches, deleted branches and any event other than a push are ignored.
      </p>
      {base && !base.url && (
        <p className="callout">
          GitHub can't reach this address from the internet yet: set a <strong>Webhook domain</strong> (or a Console domain) on the{' '}
          <Link to="/">System page</Link> and this URL becomes <code>https://&lt;that domain&gt;/webhooks/…</code>.
        </p>
      )}
      <CopyField label="Payload URL" value={url} />
      {app.webhookSecret && <CopyField label="Secret" value={app.webhookSecret} />}
      <p className="muted">
        In the GitHub repository: <strong>Settings → Webhooks → Add webhook</strong>. Payload URL and Secret as above, content type{' '}
        <code>application/json</code>, and <strong>Just the push event</strong>.
        {hooksPage && (
          <>
            {' '}
            <a className="link" href={`https://github.com/${hooksPage}/settings/hooks/new`} target="_blank" rel="noreferrer">
              Open it for {hooksPage} ↗
            </a>
          </>
        )}
      </p>

      <div className="row-between">
        <h4 style={{ margin: 0 }}>Recent deliveries</h4>
        <button className="ghost" onClick={loadLog}>Refresh</button>
      </div>
      {log === null ? (
        <p className="muted">loading…</p>
      ) : log.length === 0 ? (
        <p className="muted">Nothing received yet. After you add the webhook, GitHub sends a test call (a “ping”) and it shows up here.</p>
      ) : (
        <table className="tool-table">
          <thead>
            <tr><th>Received</th><th>Event</th><th>Result</th><th>What happened</th></tr>
          </thead>
          <tbody>
            {log.map((d) => (
              <tr key={d.id}>
                <td className="muted">{when(d.at)}</td>
                <td>{d.event || '—'}</td>
                <td><span className={`badge ${RESULT_BADGE[d.result] ?? 'badge-missing'}`}>{d.result}</span></td>
                <td>{d.detail}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  )
}
