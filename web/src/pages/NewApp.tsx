import { useEffect, useState, type FormEvent } from 'react'
import { Link, useNavigate, useSearchParams } from 'react-router-dom'
import { api } from '../api'
import type { AccessMethod } from '../types'
import AccessMethodPicker from '../components/AccessMethodPicker'
import { RUNTIME_OPTIONS, RUNTIME_PRESETS } from '../runtimes'
import FolderPicker from '../components/FolderPicker'

export default function NewApp() {
  const navigate = useNavigate()
  // "Deploy from deployhelper" on the Sites page opens this form filled in from what
  // was found on the server (adopt=1), so an existing site becomes an app in one step.
  const [q] = useSearchParams()
  const adopting = q.get('adopt') === '1'
  const buildDir = q.get('buildDir') ?? ''
  const found = q.get('repo') ?? ''
  const [name, setName] = useState(q.get('name') ?? '')
  const [repoUrl, setRepoUrl] = useState(found)
  const [branch, setBranch] = useState(q.get('branch') || 'main')
  const [runtime, setRuntime] = useState(adopting ? 'static' : 'node')
  const [workdir, setWorkdir] = useState(q.get('workdir') ?? '')
  const [appsDir, setAppsDir] = useState('')
  const [picking, setPicking] = useState(false)
  // An ssh remote only works with a key, and deployhelper uses its own, so suggest that.
  const [accessMethod, setAccessMethod] = useState<AccessMethod>(adopting && /^(git@|ssh:\/\/)/.test(found) ? 'ssh' : 'none')
  const [accessToken, setAccessToken] = useState('')
  const [accessUser, setAccessUser] = useState('')
  const [installCmd, setInstallCmd] = useState(adopting ? q.get('install') ?? '' : RUNTIME_PRESETS.node.installCmd)
  const [buildCmd, setBuildCmd] = useState(adopting ? q.get('build') ?? '' : RUNTIME_PRESETS.node.buildCmd)
  const [startCmd, setStartCmd] = useState(adopting ? '' : RUNTIME_PRESETS.node.startCmd)
  const [port, setPort] = useState(3000)
  const [error, setError] = useState('')
  // "Check access" tries the repo with the git access already on the server. If that works there
  // is nothing to set up, so the deploy key / token choices stay out of the way.
  const [probe, setProbe] = useState<{ ok: boolean; message: string } | null>(null)
  const [probing, setProbing] = useState(false)
  const [otherMethod, setOtherMethod] = useState(false)
  const [submitting, setSubmitting] = useState(false)

  useEffect(() => {
    api.systemInfo().then((i) => setAppsDir(i.appsDir)).catch(() => {})
  }, [])

  function applyPreset(r: string) {
    setRuntime(r)
    const preset = RUNTIME_PRESETS[r]
    if (preset) {
      setInstallCmd(preset.installCmd)
      setBuildCmd(preset.buildCmd)
      setStartCmd(preset.startCmd)
    }
  }

  async function checkAccess() {
    setProbing(true)
    setProbe(null)
    setOtherMethod(false)
    try {
      const res = await api.probeAccess(repoUrl, branch)
      setProbe(res)
      if (res.ok) {
        setAccessMethod('system')
        if (res.repoUrl) setRepoUrl(res.repoUrl)
      }
    } catch (err) {
      setProbe({ ok: false, message: (err as Error).message })
    } finally {
      setProbing(false)
    }
  }

  async function onSubmit(e: FormEvent) {
    e.preventDefault()
    setError('')
    setSubmitting(true)
    try {
      const app = await api.createApp({
        name,
        repoUrl,
        branch,
        runtime,
        workdir: workdir.trim() || undefined,
        installCmd,
        buildCmd,
        startCmd,
        port: Number(port),
        accessMethod,
        accessToken: accessMethod === 'token' ? accessToken : undefined,
        accessUser: accessMethod === 'token' ? accessUser : undefined,
        adopt: adopting || undefined,
        buildDir: adopting && buildDir ? buildDir : undefined,
      })
      navigate(`/apps/${app.id}`)
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <div>
      <h1>{adopting ? 'Deploy an existing site' : 'New single app'}</h1>
      {!adopting && (
        <p className="callout">
          One repository with a frontend and a backend (or several)? <Link to="/projects/new">Create a project</Link> instead: one
          checkout, every folder deployed with one button.
        </p>
      )}
      {adopting && (
        <div className="callout">
          <strong>This site is already running on the server.</strong> It stays exactly where it is and keeps being served by
          your Caddyfile; deployhelper will only pull the latest code from GitHub into <code>{workdir}</code>, run the
          commands below, and make sure <code>{buildDir || 'the build folder'}</code> has an <code>index.html</code>.
          Each deploy replaces files git tracks with GitHub's version, so edits made by hand on the server are overwritten;
          untracked files such as <code>.env</code> and <code>node_modules</code> are left alone. Don't use{' '}
          <em>Publish</em> on the next page: your Caddyfile already serves this site.
        </div>
      )}
      <form className="form" onSubmit={onSubmit}>
        <label>
          Name
          <input
            value={name}
            onChange={(e) => setName(e.target.value.toLowerCase())}
            required
            placeholder="my-api"
            pattern="[a-z0-9][a-z0-9\-]{0,39}"
            title="Lowercase letters, digits and hyphens"
          />
          <span className="hint">Lowercase letters, digits and hyphens. Used for the folder and service name.</span>
        </label>
        <label>
          Repository URL
          <input
            value={repoUrl}
            onChange={(e) => {
              setRepoUrl(e.target.value)
              setProbe(null)
            }}
            required
            placeholder={accessMethod === 'token' ? 'https://github.com/you/repo' : 'git@github.com:you/repo.git'}
          />
          <span className="hint">
            Paste either form. It's converted to the right one for the access method you pick.
          </span>
        </label>
        <div className="field">
          <span className="field-label">Repository access</span>
          <div className="row" style={{ marginBottom: 0 }}>
            <button type="button" className="ghost" onClick={checkAccess} disabled={probing || !repoUrl.trim()}>
              {probing ? 'Checking…' : 'Check access'}
            </button>
            <span className="hint">Tries this repository with the git access already on this server.</span>
          </div>
          {probe?.ok && (
            <p className="callout">
              {probe.message} Using the git access already on this server, so there is no deploy key or token to set up.{' '}
              <button type="button" className="ghost" onClick={() => setOtherMethod((v) => !v)}>
                {otherMethod ? 'Hide other methods' : 'Use a different method'}
              </button>
            </p>
          )}
          {probe && !probe.ok && (
            <p className="error">
              {probe.message} Pick another way to give the server access below.
            </p>
          )}
          {(!probe?.ok || otherMethod) && <AccessMethodPicker value={accessMethod} onChange={setAccessMethod} />}
          {accessMethod === 'ssh' && (
            <p className="callout">
              After you create the app, its public key appears on the next screen. Add it to your
              repository as a read-only deploy key, then press "Test access".
            </p>
          )}
          {accessMethod === 'token' && (
            <>
              <label>
                Access token
                <input
                  type="password"
                  value={accessToken}
                  onChange={(e) => setAccessToken(e.target.value)}
                  placeholder="ghp_… or github_pat_…"
                  autoComplete="off"
                  required
                />
                <span className="hint">
                  Give it read-only access to this one repository. It's stored on this server and never
                  shown again.
                </span>
              </label>
              <label>
                Token username (optional)
                <input
                  value={accessUser}
                  onChange={(e) => setAccessUser(e.target.value)}
                  placeholder="x-access-token"
                />
                <span className="hint">Leave empty for GitHub and GitLab. Bitbucket needs your username.</span>
              </label>
            </>
          )}
        </div>
        <label>
          Branch
          <input value={branch} onChange={(e) => setBranch(e.target.value)} />
        </label>
        <label>
          Runtime preset
          <select value={runtime} onChange={(e) => applyPreset(e.target.value)}>
            {RUNTIME_OPTIONS.map((o) => (
              <option key={o.value} value={o.value}>
                {o.label}
              </option>
            ))}
          </select>
        </label>
        <label>
          Folder (optional)
          <div className="row" style={{ marginBottom: 0 }}>
            <input
              value={workdir}
              onChange={(e) => setWorkdir(e.target.value)}
              placeholder={`${appsDir || '<apps folder>'}/${name || '<name>'}/repo`}
            />
            <button type="button" className="ghost" onClick={() => setPicking(true)}>
              Browse…
            </button>
          </div>
          <span className="hint">
            Leave empty to use the default apps folder (<code>{appsDir || '…'}</code>, changeable on the System page). Or choose any
            folder: the code is checked out straight into it, so it must be empty or already be a checkout of this repository.
            Every deploy resets that checkout to the branch on the git host, so changes you haven't pushed are discarded.
            Paths use letters, digits and <code>. _ - @ + :</code> only.
          </span>
        </label>
        <label>
          Install command
          <textarea className="code-edit" rows={2} spellCheck={false} value={installCmd} onChange={(e) => setInstallCmd(e.target.value)} />
          <span className="hint">One command per line; a line that fails stops the deploy.</span>
        </label>
        <label>
          Build command
          <textarea className="code-edit" rows={2} spellCheck={false} value={buildCmd} onChange={(e) => setBuildCmd(e.target.value)} />
        </label>
        {runtime === 'static' ? (
          <p className="hint" style={{ margin: 0 }}>
            No start command needed: after each deploy Caddy serves the files the build produces. Set the
            domain and the build folder on the next screen. If this frontend talks to a backend, add its
            address as an environment variable (for example <code>VITE_API_URL</code>) before you deploy.
          </p>
        ) : (
          <label>
            Start command
            <input value={startCmd} onChange={(e) => setStartCmd(e.target.value)} required />
          </label>
        )}
        {runtime !== 'static' && (
          <label>
            Port
            <input type="number" value={port} onChange={(e) => setPort(Number(e.target.value))} />
            <span className="hint">The port the app listens on. It is also given to the app as the PORT variable.</span>
          </label>
        )}
        {error && <p className="error">{error}</p>}
        <button type="submit" disabled={submitting}>
          {submitting ? 'Creating…' : 'Create app'}
        </button>
      </form>
      {picking && (
        <FolderPicker
          title="Choose the folder for this app"
          start={workdir || appsDir}
          onClose={() => setPicking(false)}
          onPick={(p) => {
            setWorkdir(p)
            setPicking(false)
          }}
        />
      )}
    </div>
  )
}
