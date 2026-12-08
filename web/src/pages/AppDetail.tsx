import { useEffect, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { api, ApiError } from '../api'
import type { App, DeployLog, ServiceAction, UpdateAppBody } from '../types'
import LogStream from '../components/LogStream'
import RepoAccess from '../components/RepoAccess'
import LiveLog from '../components/LiveLog'
import SitePanel from '../components/SitePanel'
import HealthPanel from '../components/HealthPanel'
import AutoDeployPanel from '../components/AutoDeployPanel'
import EnvEditor from '../components/EnvEditor'
import SudoPrompt from '../components/SudoPrompt'
import AppSettings from '../components/AppSettings'
import DeleteAppDialog from '../components/DeleteAppDialog'
import FolderFix, { FOLDER_NOT_EMPTY } from '../components/FolderFix'

export default function AppDetail() {
  const { id } = useParams<{ id: string }>()
  const navigate = useNavigate()
  const [app, setApp] = useState<App | null>(null)
  const [status, setStatus] = useState('unknown')
  const [logs, setLogs] = useState<DeployLog[]>([])
  const [activeJob, setActiveJob] = useState<string | null>(null)
  const [installed, setInstalled] = useState(false)
  const [isRoot, setIsRoot] = useState(true)
  const [appsDir, setAppsDir] = useState('')
  // Asks for the sudo password when an action turns out to need root.
  const [sudo, setSudo] = useState<{ title: string; run: (password: string) => Promise<void> } | null>(null)
  const [confirmDelete, setConfirmDelete] = useState(false)
  const [editingSettings, setEditingSettings] = useState(false)
  const [serviceStale, setServiceStale] = useState(false)
  const [healthKey, setHealthKey] = useState(0)
  const [showLogs, setShowLogs] = useState(false)
  const [busy, setBusy] = useState('')
  const [notice, setNotice] = useState('')

  function refresh() {
    if (!id) return
    api.getApp(id).then(setApp)
    api.appStatus(id).then((s) => { setStatus(s.status); setInstalled(s.installed) }).catch(() => {})
    api.deployLogs(id).then((l) => setLogs(l ?? [])).catch(() => {})
  }

  useEffect(refresh, [id])
  useEffect(() => {
    api.systemInfo().then((i) => { setIsRoot(i.root); setAppsDir(i.appsDir) }).catch(() => {})
  }, [])

  if (!app) return <p>loading…</p>

  const hasService = app.startCmd !== '' && app.runtime !== 'static'
  const part = !!app.projectId

  async function runDeploy() {
    if (!id) return
    setBusy('deploy')
    try {
      const { jobId } = await api.deploy(id)
      setActiveJob(jobId)
    } catch (err) {
      setNotice(`error: ${(err as Error).message}`)
    } finally {
      setBusy('')
      refresh()
    }
  }

  // Moves an app whose first clone failed into a new folder, then deploys again. Asks for
  // the sudo password if Caddy has to follow (a published frontend) and the agent isn't root.
  async function moveAndDeploy(workdir: string) {
    if (!id || !app) return
    const done = await new Promise<boolean>((resolve, reject) => {
      api.moveFolder(id, workdir).then(() => resolve(true)).catch((err) => {
        if (err instanceof ApiError && err.code === 'needs_root') {
          setSudo({
            title: `Move ${app.name} to ${workdir}`,
            run: async (pw) => {
              await api.moveFolder(id, workdir, pw)
              await runDeploy()
            },
          })
          resolve(false)
        } else reject(err)
      })
    })
    if (done) await runDeploy()
  }

  async function runSystemd() {
    if (!id) return
    setBusy('systemd')
    try {
      const res = await api.writeSystemd(id)
      setNotice(res.warning ? `warning: ${res.warning}` : 'systemd unit written and started')
      if (!res.warning) setServiceStale(false)
    } catch (err) {
      setNotice(`error: ${(err as Error).message}`)
    } finally {
      setBusy('')
      refresh()
    }
  }

  // Runs an action that may need root. On a server it just runs; elsewhere the
  // agent answers "needs_root" and we ask for the sudo password and retry.
  // Resolves true when it finished without asking.
  async function withSudo(title: string, run: (password?: string) => Promise<void>): Promise<boolean> {
    try {
      await run()
      return true
    } catch (err) {
      if (err instanceof ApiError && err.code === 'needs_root') {
        setSudo({ title, run: (pw) => run(pw) })
      } else {
        setNotice(`error: ${(err as Error).message}`)
      }
      return false
    }
  }

  async function serviceAction(action: ServiceAction) {
    if (!id || !app) return
    setBusy(action)
    setNotice('')
    try {
      await withSudo(`${action[0].toUpperCase()}${action.slice(1)} ${app.name}`, async (pw) => {
        await api.serviceAction(id, action, pw)
        setNotice(action === 'stop' ? 'stopped; it stays off after a reboot until you start it' : `${action === 'start' ? 'started' : 'restarted'}`)
      })
    } finally {
      setBusy('')
      refresh()
    }
  }

  async function saveSettings(body: UpdateAppBody) {
    if (!id) return
    const finish = async (pw?: string) => {
      const res = await api.updateApp(id, body, pw)
      setApp(res.app)
      setServiceStale(res.needsServiceUpdate)
      setEditingSettings(false)
      setNotice('settings saved; they apply from the next deploy')
      refresh()
    }
    try {
      await finish()
    } catch (err) {
      if (err instanceof ApiError && err.code === 'needs_root') {
        setSudo({ title: 'Update the port in Caddy', run: finish })
        return
      }
      throw err
    }
  }

  async function finishDelete(deleteFiles: boolean) {
    if (!id || !app) return
    setConfirmDelete(false)
    await withSudo(`Delete ${app.name}`, async (pw) => {
      await api.deleteApp(id, { sudoPassword: pw, deleteFiles })
      navigate(app.projectId ? `/projects/${app.projectId}` : '/apps')
    })
  }

  const managedFolder = appsDir !== '' && app.workdir === `${appsDir}/${app.name}/repo`

  return (
    <div>
      {part ? (
        <Link to={`/projects/${app.projectId}`} className="crumb">← Project</Link>
      ) : (
        <Link to="/" className="crumb">← Projects</Link>
      )}
      <div className="page-head" style={{ marginBottom: 8 }}>
        <div>
          <div className="row" style={{ margin: 0, gap: 12 }}>
            <h1 style={{ margin: 0 }}>{app.name}</h1>
            {hasService && <span className={`badge ${status === 'active' ? 'badge-ok' : status === 'failed' ? 'badge-error' : 'badge-missing'}`}>{status}</span>}
          </div>
          <p className="muted">
            {part ? (
              <>
                {app.kind} in <code>{app.subdir === '.' ? '/' : `${app.subdir}/`}</code> of the project
                {hasService && <> · port {app.port}</>}
              </>
            ) : (
              <>
                {app.repoUrl} · branch {app.branch}
              </>
            )}
          </p>
        </div>
      </div>

      <div className="button-row">
        <button onClick={runDeploy} disabled={busy === 'deploy'}>
          {busy === 'deploy' ? 'Starting…' : part ? 'Deploy the project' : 'Deploy now'}
        </button>
        {hasService && (
          <>
            {installed && (
              status === 'active' ? (
                <button className="ghost" onClick={() => serviceAction('stop')} disabled={busy !== ''}>
                  {busy === 'stop' ? 'Stopping…' : 'Stop'}
                </button>
              ) : (
                <button className="ghost" onClick={() => serviceAction('start')} disabled={busy !== ''}>
                  {busy === 'start' ? 'Starting…' : 'Start'}
                </button>
              )
            )}
            {installed && (
              <button className="ghost" onClick={() => serviceAction('restart')} disabled={busy !== ''}>
                {busy === 'restart' ? 'Restarting…' : 'Restart'}
              </button>
            )}
            <button className="ghost" onClick={runSystemd} disabled={busy === 'systemd'}>
              {busy === 'systemd' ? 'Writing…' : installed ? 'Update service' : 'Write & start systemd service'}
            </button>
            <button className="ghost" onClick={() => setShowLogs((v) => !v)}>
              {showLogs ? 'Hide live logs' : 'Live logs'}
            </button>
          </>
        )}
        <button className="danger" onClick={() => setConfirmDelete(true)}>
          Delete
        </button>
      </div>
      {notice && <p className="muted">{notice}</p>}
      {serviceStale && (
        <p className="callout">
          The running service still uses the old start command or port.{' '}
          <button className="ghost" onClick={runSystemd} disabled={busy === 'systemd'}>Update service now</button>
        </p>
      )}

      {activeJob && (
        <div style={{ marginTop: '1rem' }}>
          <LogStream jobId={activeJob} onDone={refresh}>
            {(lines, finished) =>
              finished && !app.adoption && lines.some((l) => FOLDER_NOT_EMPTY.test(l.text)) ? (
                <FolderFix key={activeJob} app={app} onMove={moveAndDeploy} />
              ) : null
            }
          </LogStream>
        </div>
      )}

      {showLogs && (
        <div style={{ marginTop: '1rem' }}>
          <LiveLog source={`app:${app.id}`} />
        </div>
      )}

      {!part && (
        <>
          <h2>Repository access</h2>
          <RepoAccess appId={app.id} onChanged={refresh} />
        </>
      )}

      <h2>Publish on a domain</h2>
      {app.adoption && (
        <p className="callout">
          This site was already on the server and is served by a site block you wrote in your Caddyfile
          {app.adoption.buildDir && <> (from <code>{app.adoption.buildDir}</code>)</>}. Leave publishing off, or Caddy will see the same
          domain twice and refuse the change. Deploys pull into <code>{app.workdir}</code>
          {app.adoption.keepRemote ? ' and use the checkout’s own git remote' : ''}; files created by a deploy are handed back to the
          folder’s owner, and nothing untracked is ever deleted.
        </p>
      )}
      <SitePanel app={app} isRoot={isRoot} onChanged={() => { refresh(); setHealthKey((k) => k + 1) }} />

      <h2>Health</h2>
      <HealthPanel appId={app.id} refreshKey={healthKey} />

      <h2>Environment variables</h2>
      <EnvEditor appId={app.id} isStatic={!hasService} onSaveAndDeploy={runDeploy} />

      {!part && (
        <>
          <h2>Auto deploy</h2>
          <AutoDeployPanel app={app} />
        </>
      )}

      <h2>Settings</h2>
      <AppSettings app={app} editing={editingSettings} onEditingChange={setEditingSettings} onSave={saveSettings} />

      <h2>Deploy history</h2>
      {part ? (
        <p className="muted">
          This part deploys with its project: see the history and auto-deploy on the <Link className="link" to={`/projects/${app.projectId}`}>project page</Link>.
        </p>
      ) : logs.length === 0 ? (
        <p className="muted">No deploys yet.</p>
      ) : (
        <table className="tool-table">
          <thead>
            <tr><th>Trigger</th><th>Status</th><th>Started</th><th>Finished</th><th></th></tr>
          </thead>
          <tbody>
            {logs.map((l) => (
              <tr key={l.id}>
                <td>{l.trigger}</td>
                <td>
                  <span className={`badge ${l.status === 'success' ? 'badge-ok' : l.status === 'failed' ? 'badge-error' : 'badge-missing'}`}>
                    {l.status}
                  </span>
                </td>
                <td className="muted">{l.startedAt}</td>
                <td className="muted">{l.finishedAt ?? '—'}</td>
                <td>
                  <button className="ghost" onClick={() => setActiveJob(l.jobId)}>
                    View log
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {confirmDelete && (
        <DeleteAppDialog app={app} managedFolder={managedFolder} onConfirm={finishDelete} onCancel={() => setConfirmDelete(false)} />
      )}
      {sudo && (
        <SudoPrompt
          title={sudo.title}
          onCancel={() => setSudo(null)}
          onSubmit={async (password) => {
            await sudo.run(password)
            setSudo(null)
            refresh()
          }}
        />
      )}
    </div>
  )
}
