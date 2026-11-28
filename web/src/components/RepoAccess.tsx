import { useCallback, useEffect, useState } from 'react'
import { api } from '../api'
import type { AccessMethod, AppAccess } from '../types'
import AccessMethodPicker from './AccessMethodPicker'
import CopyField from './CopyField'

export default function RepoAccess({ appId, onChanged }: { appId: string; onChanged: () => void }) {
  const [info, setInfo] = useState<AppAccess | null>(null)
  const [method, setMethod] = useState<AccessMethod>('none')
  const [token, setToken] = useState('')
  const [tokenUser, setTokenUser] = useState('')
  const [saving, setSaving] = useState(false)
  const [testing, setTesting] = useState(false)
  const [error, setError] = useState('')
  const [result, setResult] = useState<{ ok: boolean; message: string } | null>(null)

  const load = useCallback(async () => {
    try {
      const i = await api.getAccess(appId)
      setInfo(i)
      setMethod(i.method)
      setTokenUser(i.accessUser)
    } catch (err) {
      setError((err as Error).message)
    }
  }, [appId])

  useEffect(() => {
    load()
  }, [load])

  if (!info) return error ? <p className="error">{error}</p> : null

  const dirty = method !== info.method || token !== '' || (method === 'token' && tokenUser !== info.accessUser)

  async function save() {
    setSaving(true)
    setError('')
    setResult(null)
    try {
      await api.setAccess(appId, {
        method,
        token: token || undefined,
        tokenUser: method === 'token' ? tokenUser : undefined,
      })
      setToken('')
      await load()
      onChanged()
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setSaving(false)
    }
  }

  async function test() {
    setTesting(true)
    setError('')
    setResult(null)
    try {
      setResult(await api.testAccess(appId))
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setTesting(false)
    }
  }

  async function regenerate() {
    if (!confirm('Generate a new key? The current one stops working, so you must add the new public key to your repository.')) return
    setError('')
    setResult(null)
    try {
      await api.regenerateKey(appId)
      await load()
    } catch (err) {
      setError((err as Error).message)
    }
  }

  return (
    <div className="panel">
      <p className="muted" style={{ marginTop: 0 }}>
        Repository: <code>{info.repoUrl}</code>
      </p>
      <AccessMethodPicker value={method} onChange={setMethod} />

      {method === 'ssh' && info.method !== 'ssh' && (
        <p className="callout">Save to generate this app's deploy key. Its public key will appear here.</p>
      )}
      {info.method !== 'ssh' && method !== info.method && info.method === 'token' && (
        <p className="hint" style={{ marginTop: 8 }}>Switching away forgets the saved token.</p>
      )}
      {info.method === 'ssh' && method !== 'ssh' && (
        <p className="hint" style={{ marginTop: 8 }}>Switching away deletes this app's deploy key.</p>
      )}

      {method === 'token' && (
        <div className="form" style={{ marginTop: 12 }}>
          <label>
            Access token {info.method === 'token' && info.hasToken && <span className="tag">saved</span>}
            <input
              type="password"
              value={token}
              onChange={(e) => setToken(e.target.value)}
              placeholder={info.method === 'token' && info.hasToken ? 'Enter a new token to replace it' : 'ghp_… or github_pat_…'}
              autoComplete="off"
            />
          </label>
          <label>
            Token username (optional)
            <input value={tokenUser} onChange={(e) => setTokenUser(e.target.value)} placeholder="x-access-token" />
          </label>
        </div>
      )}

      <div className="button-row" style={{ marginBottom: 0 }}>
        <button onClick={save} disabled={!dirty || saving}>
          {saving ? 'Saving…' : 'Save access'}
        </button>
        <button
          className="ghost"
          onClick={test}
          disabled={testing || dirty}
          title={dirty ? 'Save your changes first' : undefined}
        >
          {testing ? 'Testing…' : 'Test access'}
        </button>
      </div>

      {error && <p className="error" style={{ marginTop: 10 }}>{error}</p>}
      {result && <div className={`access-result ${result.ok ? 'ok' : 'fail'}`}>{result.message}</div>}

      {info.method === 'ssh' && info.key && (
        <div style={{ marginTop: 18 }}>
          <h3 style={{ margin: '0 0 8px', fontSize: 13 }}>Deploy key</h3>
          <CopyField label="Public key" value={info.key.publicKey} />
          <CopyField label="Fingerprint" value={info.key.fingerprint} />
          <ol className="steps">
            <li>
              GitHub: open the repository, then <b>Settings → Deploy keys → Add deploy key</b>. GitLab:{' '}
              <b>Settings → Repository → Deploy keys</b>. Bitbucket: <b>Repository settings → Access keys</b>.
            </li>
            <li>Paste the public key above. Leave write access <b>off</b>; deploying only needs to read.</li>
            <li>Come back and press <b>Test access</b>.</li>
          </ol>
          <button className="ghost" onClick={regenerate}>
            Generate a new key
          </button>
        </div>
      )}
    </div>
  )
}
