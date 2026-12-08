import { useEffect, useMemo, useRef, useState, type FormEvent } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { api, ApiError, projects } from '../api'
import type { AccessMethod, PartInput, ProjectScan } from '../types'
import FolderEditor, { choiceFrom, type FolderChoice } from '../components/FolderEditor'
import { toEnvMap } from '../components/EnvRows'
import CopyField from '../components/CopyField'
import FolderPicker from '../components/FolderPicker'
import SudoPrompt from '../components/SudoPrompt'

type Access = { method: AccessMethod; token: string; user: string; keyId: string; publicKey: string }

const repoName = (url: string) =>
  url
    .trim()
    .replace(/\.git$/, '')
    .split(/[/:]/)
    .filter(Boolean)
    .pop()
    ?.toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 30) ?? ''

// Variables a frontend uses to find its backend, and a backend uses to allow its frontends.
const API_VAR = /(^|_)(API|BACKEND|SERVER)(_BASE)?_?(URL|BASE|ORIGIN|HOST|ENDPOINT)$/
const ORIGINS_VAR = /^(CORS_ORIGINS?|ALLOWED_ORIGINS?|CLIENT_URLS?|FRONTEND_URLS?|WEB_ORIGINS?)$/

export default function NewProject() {
  const navigate = useNavigate()
  const [repoUrl, setRepoUrl] = useState('')
  const [branch, setBranch] = useState('main')
  const [access, setAccess] = useState<Access>({ method: 'system', token: '', user: '', keyId: '', publicKey: '' })
  const [needsAccess, setNeedsAccess] = useState('') // why the server's own access didn't work
  const [checking, setChecking] = useState(false)
  const [error, setError] = useState('')
  const [scan, setScan] = useState<ProjectScan | null>(null)
  const [choices, setChoices] = useState<FolderChoice[]>([])
  const [installCmd, setInstallCmd] = useState('')
  const [name, setName] = useState('')
  const [workdir, setWorkdir] = useState('')
  const [appsDir, setAppsDir] = useState('')
  const [picking, setPicking] = useState(false)
  const [manualPath, setManualPath] = useState('')
  const [creating, setCreating] = useState(false)
  const [askSudo, setAskSudo] = useState(false)
  const auto = useRef<Record<string, string>>({}) // values filled in for the person, by "folder:KEY"

  useEffect(() => {
    api.systemInfo().then((i) => setAppsDir(i.appsDir)).catch(() => {})
  }, [])

  const accessBody = (method: AccessMethod = access.method) => ({
    repoUrl: scan?.repoUrl ?? repoUrl.trim(),
    branch: branch.trim() || 'main',
    accessMethod: method,
    accessToken: method === 'token' ? access.token : undefined,
    accessUser: method === 'token' ? access.user : undefined,
    keyId: method === 'ssh' ? access.keyId : undefined,
  })

  async function runScan(method: AccessMethod) {
    setError('')
    setChecking(true)
    try {
      const res = await projects.scan({ ...accessBody(method), repoUrl: repoUrl.trim() })
      setAccess((a) => ({ ...a, method }))
      setNeedsAccess('')
      setScan(res)
      setRepoUrl(res.repoUrl)
      setChoices(res.scan.folders.map(choiceFrom))
      setInstallCmd(res.scan.installCmd)
      if (!name) setName(repoName(res.repoUrl))
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setChecking(false)
    }
  }

  // First try the git access the server already has (its SSH key); only when that fails ask how
  // the server should read the repository.
  async function start(e: FormEvent) {
    e.preventDefault()
    setScan(null)
    setError('')
    setChecking(true)
    try {
      const probe = await api.probeAccess(repoUrl.trim(), branch.trim() || 'main')
      if (probe.ok) {
        if (probe.repoUrl) setRepoUrl(probe.repoUrl)
        setChecking(false)
        await runScanWith(probe.repoUrl || repoUrl.trim())
        return
      }
      setNeedsAccess(probe.message)
      setAccess((a) => ({ ...a, method: a.method === 'system' ? 'none' : a.method }))
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setChecking(false)
    }
  }

  async function runScanWith(url: string) {
    setChecking(true)
    try {
      const res = await projects.scan({ repoUrl: url, branch: branch.trim() || 'main', accessMethod: 'system' })
      setAccess((a) => ({ ...a, method: 'system' }))
      setNeedsAccess('')
      setScan(res)
      setRepoUrl(res.repoUrl)
      setChoices(res.scan.folders.map(choiceFrom))
      setInstallCmd(res.scan.installCmd)
      if (!name) setName(repoName(res.repoUrl))
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setChecking(false)
    }
  }

  async function makeKey() {
    setError('')
    try {
      const k = await projects.newKey()
      setAccess((a) => ({ ...a, method: 'ssh', keyId: k.keyId, publicKey: k.publicKey }))
    } catch (err) {
      setError((err as Error).message)
    }
  }

  // Fill a frontend's API address from the backend's domain, and a backend's allowed origins
  // from the frontends' domains, unless the person typed their own value.
  function update(i: number, c: FolderChoice) {
    const next = choices.map((x, j) => (j === i ? c : x))
    const backend = next.find((x) => x.kind === 'backend' && x.domain)
    const fronts = next.filter((x) => x.kind === 'frontend' && x.domain)
    const fill = (x: FolderChoice, test: RegExp, value: string) => ({
      ...x,
      env: x.env.map((e) => {
        const k = `${x.folder.path}:${e.key}`
        const mine = e.value === '' || e.value === auto.current[k] || /localhost|127\.0\.0\.1/.test(e.value)
        if (!test.test(e.key) || !mine || !value) return e
        auto.current[k] = value
        return { ...e, value }
      }),
    })
    setChoices(
      next.map((x) => {
        if (x.kind === 'frontend' && backend) return fill(x, API_VAR, `https://${backend.domain}`)
        if (x.kind === 'backend' && fronts.length) return fill(x, ORIGINS_VAR, fronts.map((f) => `https://${f.domain}`).join(','))
        return x
      }),
    )
  }

  function addManual() {
    const path = manualPath.trim().replace(/^\.?\/+|\/+$/g, '') || '.'
    if (choices.some((c) => c.folder.path === path)) return
    setChoices([
      ...choices,
      choiceFrom({ path, name: path, kind: 'frontend', why: 'added by you', framework: '', buildCmd: '', startCmd: '', outputDir: 'dist', env: [], hasPrisma: false, packageJson: false }),
    ])
    setManualPath('')
  }

  const chosen = choices.filter((c) => c.kind !== 'skip')
  const nameOk = /^[a-z0-9][a-z0-9-]{0,29}$/.test(name)
  const counts = useMemo(() => {
    const n = { frontend: 0, backend: 0, build: 0 }
    for (const c of chosen) n[c.kind as keyof typeof n]++
    return n
  }, [chosen])

  const parts = (): PartInput[] =>
    chosen.map((c) => ({
      path: c.folder.path,
      kind: c.kind,
      buildCmd: c.buildCmd,
      startCmd: c.startCmd,
      outputDir: c.outputDir,
      domain: c.domain,
      www: c.www,
      env: toEnvMap(c.env),
    }))

  async function create(sudoPassword?: string) {
    setCreating(true)
    setError('')
    try {
      const p = await projects.create({
        ...accessBody(),
        name,
        workdir: workdir.trim() || undefined,
        installCmd,
        parts: parts(),
        sudoPassword,
      })
      const { jobId } = await projects.deploy(p.id)
      navigate(`/projects/${p.id}?job=${jobId}`)
    } catch (err) {
      if (err instanceof ApiError && err.code === 'needs_root') {
        setAskSudo(true)
      } else {
        setError((err as Error).message)
        if (sudoPassword) throw err
      }
    } finally {
      setCreating(false)
    }
  }

  const step1Done = scan !== null

  return (
    <div>
      <Link to="/" className="crumb">← Projects</Link>
      <div className="page-head">
        <div>
          <h1>New project</h1>
          <p className="muted">
            Point at a repository. Its folders are found for you; say which is a frontend and which is a backend, and everything
            is deployed from one checkout with one button.
          </p>
        </div>
      </div>

      <div className="wizard">
        <form className={`step${step1Done ? ' done' : ''}`} onSubmit={start}>
          <div className="step-head">
            <span className="step-num">{step1Done ? '✓' : 1}</span>
            <div>
              <h3>Repository</h3>
              <p className="muted">GitHub, GitLab or any git address, https or SSH.</p>
            </div>
          </div>
          <div className="grid-3">
            <label className="field">
              Repository URL
              <input
                value={repoUrl}
                onChange={(e) => {
                  setRepoUrl(e.target.value)
                  setScan(null)
                  setNeedsAccess('')
                }}
                placeholder="git@github.com:you/your-repo.git"
                spellCheck={false}
                required
                autoFocus
              />
            </label>
            <label className="field">
              Branch
              <input value={branch} onChange={(e) => setBranch(e.target.value)} spellCheck={false} />
            </label>
          </div>
          {!needsAccess && (
            <div className="row" style={{ marginTop: 16, marginBottom: 0 }}>
              <button type="submit" disabled={checking || !repoUrl.trim()}>
                {checking ? 'Reading the repository…' : step1Done ? 'Read again' : 'Continue'}
              </button>
              {step1Done && (
                <span className="hint">
                  {access.method === 'system'
                    ? 'Read with the git access this server already has.'
                    : access.method === 'ssh'
                      ? 'Read with the deploy key.'
                      : access.method === 'token'
                        ? 'Read with the access token.'
                        : 'Public repository.'}
                </span>
              )}
            </div>
          )}

          {needsAccess && (
            <div className="stack" style={{ marginTop: 16 }}>
              <p className="callout warn" style={{ margin: 0 }}>
                The server can't read this repository with the access it already has: {needsAccess} Choose how it should:
              </p>
              <div className="tabs-pill" style={{ margin: 0 }}>
                {(
                  [
                    ['none', 'It’s public'],
                    ['ssh', 'Deploy key'],
                    ['token', 'Access token'],
                  ] as [AccessMethod, string][]
                ).map(([m, label]) => (
                  <button key={m} type="button" className={access.method === m ? 'on' : ''} onClick={() => setAccess((a) => ({ ...a, method: m }))}>
                    {label}
                  </button>
                ))}
              </div>
              {access.method === 'none' && (
                <div className="row" style={{ margin: 0 }}>
                  <button type="button" onClick={() => runScan('none')} disabled={checking}>
                    {checking ? 'Reading…' : 'Continue'}
                  </button>
                </div>
              )}
              {access.method === 'ssh' &&
                (access.publicKey ? (
                  <div className="stack">
                    <CopyField label="Public key" value={access.publicKey} />
                    <ol className="steps">
                      <li>
                        On GitHub open the repository → <b>Settings</b> → <b>Deploy keys</b> → <b>Add deploy key</b>.
                      </li>
                      <li>Paste the key, leave “Allow write access” off, and save.</li>
                    </ol>
                    <div className="row" style={{ margin: 0 }}>
                      <button type="button" onClick={() => runScan('ssh')} disabled={checking}>
                        {checking ? 'Reading…' : 'I’ve added it, continue'}
                      </button>
                    </div>
                  </div>
                ) : (
                  <div className="row" style={{ margin: 0 }}>
                    <button type="button" onClick={makeKey}>
                      Create a deploy key
                    </button>
                    <span className="hint">A read-only key for this repository only.</span>
                  </div>
                ))}
              {access.method === 'token' && (
                <div className="stack">
                  <div className="grid-3">
                    <label className="field">
                      Access token
                      <input type="password" value={access.token} onChange={(e) => setAccess((a) => ({ ...a, token: e.target.value }))} placeholder="github_pat_…" autoComplete="off" />
                    </label>
                    <label className="field">
                      Username <span className="hint">Bitbucket only</span>
                      <input value={access.user} onChange={(e) => setAccess((a) => ({ ...a, user: e.target.value }))} placeholder="x-access-token" />
                    </label>
                  </div>
                  <div className="row" style={{ margin: 0 }}>
                    <button type="button" onClick={() => runScan('token')} disabled={checking || !access.token}>
                      {checking ? 'Reading…' : 'Continue'}
                    </button>
                  </div>
                </div>
              )}
            </div>
          )}
          {error && !scan && <p className="error" style={{ marginTop: 12, marginBottom: 0 }}>{error}</p>}
        </form>

        <section className={`step${scan ? '' : ' disabled'}`}>
          <div className="step-head">
            <span className="step-num">2</span>
            <div>
              <h3>What's in it</h3>
              <p className="muted">
                {scan
                  ? `Found ${scan.scan.folders.length} folder${scan.scan.folders.length === 1 ? '' : 's'}. Pick what each one is; anything you skip isn't deployed.`
                  : 'The folders of the repository show up here.'}
              </p>
            </div>
          </div>
          {scan && (
            <>
              {scan.scan.workspaces && (
                <label className="field" style={{ marginBottom: 16 }}>
                  Install command <span className="hint">runs once at the root of the repository, before the builds</span>
                  <input value={installCmd} onChange={(e) => setInstallCmd(e.target.value)} spellCheck={false} />
                </label>
              )}
              {choices.length === 0 && <p className="muted">No app folders were found. Add one below.</p>}
              {choices.map((c, i) => (
                <FolderEditor key={c.folder.path} choice={c} onChange={(n) => update(i, n)} />
              ))}
              <div className="row" style={{ marginTop: 14, marginBottom: 0 }}>
                <input value={manualPath} onChange={(e) => setManualPath(e.target.value)} placeholder="another folder, e.g. apps/landing" style={{ maxWidth: 320 }} spellCheck={false} />
                <button type="button" className="ghost" onClick={addManual} disabled={!manualPath.trim()}>
                  Add folder
                </button>
              </div>
            </>
          )}
        </section>

        <section className={`step${scan && chosen.length ? '' : ' disabled'}`}>
          <div className="step-head">
            <span className="step-num">3</span>
            <div>
              <h3>Name it and deploy</h3>
              <p className="muted">
                {chosen.length
                  ? [counts.frontend && `${counts.frontend} frontend${counts.frontend > 1 ? 's' : ''}`, counts.backend && `${counts.backend} backend${counts.backend > 1 ? 's' : ''}`, counts.build && `${counts.build} shared`]
                      .filter(Boolean)
                      .join(', ') + ' will be deployed. Backends get a free port each automatically.'
                  : 'Pick at least one folder.'}
              </p>
            </div>
          </div>
          <div className="grid-2">
            <label className="field">
              Project name
              <input value={name} onChange={(e) => setName(e.target.value.toLowerCase())} placeholder="my-project" spellCheck={false} />
              <span className="hint">Lowercase letters, digits and hyphens. Parts are named after it, like {name || 'my-project'}-server.</span>
            </label>
            <label className="field">
              Folder on the server <span className="hint">optional</span>
              <div className="row" style={{ margin: 0 }}>
                <input value={workdir} onChange={(e) => setWorkdir(e.target.value)} placeholder={`${appsDir || '…'}/${name || '<name>'}/repo`} spellCheck={false} />
                <button type="button" className="ghost" onClick={() => setPicking(true)}>
                  Browse
                </button>
              </div>
              <span className="hint">Must be empty, new, or a checkout of this repository.</span>
            </label>
          </div>
          {error && scan && <p className="error" style={{ marginTop: 12 }}>{error}</p>}
          <div className="row" style={{ marginTop: 18, marginBottom: 0 }}>
            <button className="big" onClick={() => create()} disabled={creating || !nameOk || chosen.length === 0}>
              {creating ? 'Creating…' : 'Create & deploy'}
            </button>
          </div>
        </section>
      </div>

      {picking && (
        <FolderPicker
          title="Where should the code go?"
          start={workdir || appsDir}
          onClose={() => setPicking(false)}
          onPick={(p) => {
            setWorkdir(p)
            setPicking(false)
          }}
        />
      )}
      {askSudo && (
        <SudoPrompt
          title="Publish the domains"
          onCancel={() => setAskSudo(false)}
          onSubmit={async (pw) => {
            await create(pw)
            setAskSudo(false)
          }}
        />
      )}
    </div>
  )
}
