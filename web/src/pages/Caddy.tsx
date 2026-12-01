import { useCallback, useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { caddy } from '../api'
import type { CaddyBackup, CaddyScan, CaddySite } from '../types'
import { useSudo } from '../components/useSudo'

type Editor =
  | { mode: 'edit'; site: CaddySite; text: string }
  | { mode: 'add'; text: string }
  | { mode: 'file'; base: string; text: string }

const NEW_SITE = `example.com {
\treverse_proxy localhost:3000
}`

function describe(s: CaddySite): string[] {
  const out: string[] = []
  if (s.upstreams?.length) out.push('→ ' + s.upstreams.join(', '))
  if (s.roots?.length) out.push('files: ' + s.roots.join(', '))
  if (s.redirects?.length) out.push('redirects to ' + s.redirects.join(', '))
  return out
}

function siteUrl(addr: string): string | null {
  if (addr.startsWith(':') || addr.includes('*') || addr.includes('{')) return null
  return /^https?:\/\//.test(addr) ? addr : `https://${addr}`
}

export default function Caddy() {
  const [scan, setScan] = useState<CaddyScan | null>(null)
  const [loadError, setLoadError] = useState('')
  const [editor, setEditor] = useState<Editor | null>(null)
  const [editError, setEditError] = useState('')
  const [saving, setSaving] = useState(false)
  const [viewing, setViewing] = useState<CaddySite | null>(null)
  const [backups, setBackups] = useState<CaddyBackup[] | null>(null)
  const [notice, setNotice] = useState('')
  const { act, error, prompt } = useSudo()

  const load = useCallback(() => {
    setLoadError('')
    void act('Read the Caddyfile', async (pw) => {
      setScan(await caddy.scan(pw))
    })
  }, [act])
  useEffect(load, [load])

  // Runs a change; on success shows the refreshed file and closes the editor.
  function change(title: string, call: (pw?: string) => Promise<{ scan?: CaddyScan }>, done: string) {
    setEditError('')
    setSaving(true)
    void act(title, async (pw) => {
      try {
        const res = await call(pw)
        if (res.scan) setScan(res.scan)
        else load()
        setEditor(null)
        setBackups(null)
        setNotice(done)
      } catch (err) {
        // The sudo prompt handles "needs root" and a wrong password; anything else
        // is about the config itself and stays in the editor so it can be fixed.
        const e = err as { code?: string; message: string }
        if (e.code === 'needs_root' || /sudo password/i.test(e.message)) throw err
        setEditError(e.message)
      } finally {
        setSaving(false)
      }
    })
  }

  function save() {
    if (!editor) return
    if (editor.mode === 'edit') {
      change('Save the site', (pw) => caddy.editBlock(editor.site.raw, editor.text, pw), 'Saved and Caddy reloaded.')
    } else if (editor.mode === 'add') {
      change('Add the site', (pw) => caddy.addBlock(editor.text, pw), 'Added and Caddy reloaded.')
    } else {
      change('Save the Caddyfile', (pw) => caddy.saveFile(editor.base, editor.text, pw), 'Saved and Caddy reloaded.')
    }
  }

  function remove(s: CaddySite) {
    if (!confirm(`Remove ${s.head}? It is taken out of the Caddyfile and Caddy reloads. A copy of the old file is kept, so you can restore it.`)) return
    change('Remove the site', (pw) => caddy.deleteBlock(s.raw, pw), `Removed ${s.head}.`)
  }

  function reload() {
    void act('Reload Caddy', async (pw) => {
      await caddy.reload(pw)
      setNotice('Caddy reloaded.')
    })
  }

  function openBackups() {
    caddy.backups().then(setBackups).catch((e: Error) => setLoadError(e.message))
  }

  function restore(b: CaddyBackup) {
    if (!confirm('Put this earlier Caddyfile back? The current one is saved as a backup first.')) return
    change('Restore the Caddyfile', (pw) => caddy.restore(b.name, pw), 'Restored and Caddy reloaded.')
  }

  const sites = scan?.sites.filter((s) => s.kind === 'site') ?? []
  const other = scan?.sites.filter((s) => s.kind !== 'site') ?? []

  return (
    <div>
      <h1>Caddy</h1>
      <p className="muted">
        The sites in this server's real Caddyfile, including ones written by hand. Every change is checked by Caddy first,
        a backup of the old file is kept, and if Caddy refuses to reload the old file is put back.
      </p>
      {loadError && <p className="error">{loadError}</p>}
      {error && <p className="error">{error}</p>}
      {notice && <p className="callout">{notice}</p>}

      {!scan ? (
        <p className="muted">reading the Caddyfile…</p>
      ) : (
        <>
          <div className="panel">
            <div className="caddy-head">
              <div>
                <code>{scan.path}</code>{' '}
                {!scan.installed && <span className="badge badge-error">Caddy isn't installed</span>}
                {scan.installed && <span className={`badge ${scan.running ? 'badge-ok' : 'badge-missing'}`}>{scan.running ? 'running' : 'not running'}</span>}{' '}
                {scan.valid === true && <span className="badge badge-ok">valid</span>}
                {scan.valid === false && <span className="badge badge-error">has errors</span>}
              </div>
              <div className="button-row" style={{ margin: 0 }}>
                <button onClick={() => { setEditError(''); setEditor({ mode: 'add', text: NEW_SITE }) }} disabled={!scan.installed}>Add a site</button>
                <button className="ghost" onClick={() => { setEditError(''); setEditor({ mode: 'file', base: scan.content, text: scan.content }) }}>Edit the whole file</button>
                <button className="ghost" onClick={openBackups}>Backups</button>
                <button className="ghost" onClick={reload} disabled={!scan.installed}>Reload</button>
                <button className="ghost" onClick={load}>Rescan</button>
              </div>
            </div>
            {scan.problem && <p className="error" style={{ marginBottom: 0 }}>{scan.problem}</p>}
            {!scan.exists && <p className="muted" style={{ marginBottom: 0 }}>There's no Caddyfile yet. Add a site to create it.</p>}
          </div>

          <h2>Sites ({sites.length})</h2>
          <table className="tool-table">
            <thead>
              <tr><th>Address</th><th>What it does</th><th>Belongs to</th><th></th></tr>
            </thead>
            <tbody>
              {sites.map((s) => (
                <tr key={s.index}>
                  <td>
                    {(s.addresses ?? []).map((a) => {
                      const url = siteUrl(a)
                      return (
                        <div key={a}>
                          {url ? <a href={url} target="_blank" rel="noreferrer" className="link">{a}</a> : a}
                        </div>
                      )
                    })}
                  </td>
                  <td>
                    {(s.features ?? []).map((f) => <span className="tag" key={f}>{f}</span>)}
                    {describe(s).map((d) => <div className="muted" key={d}>{d}</div>)}
                  </td>
                  <td>
                    {s.app ? <Link to={`/apps/${s.appId}`}>{s.app}</Link> : <span className="muted">—</span>}
                    {s.managed ? <span className="tag">managed</span> : <span className="tag">hand-written</span>}
                  </td>
                  <td className="actions">
                    <button className="ghost" onClick={() => setViewing(s)}>View</button>
                    {!s.managed && !s.braceless && (
                      <>
                        <button className="ghost" onClick={() => { setEditError(''); setEditor({ mode: 'edit', site: s, text: s.raw }) }}>Edit</button>
                        <button className="ghost" onClick={() => remove(s)}>Remove</button>
                      </>
                    )}
                  </td>
                </tr>
              ))}
              {sites.length === 0 && <tr><td colSpan={4} className="muted">No sites in the Caddyfile.</td></tr>}
            </tbody>
          </table>
          <p className="muted">
            Sites marked <em>managed</em> are written by deployhelper from each app's Publish settings, so change those on the
            app's page. Hand-written ones can be edited or removed here.
          </p>

          {other.length > 0 && (
            <>
              <h2>Options and snippets</h2>
              <table className="tool-table">
                <tbody>
                  {other.map((s) => (
                    <tr key={s.index}>
                      <td><span className="tag">{s.kind === 'global' ? 'global options' : 'snippet'}</span> <code>{s.head || '{ … }'}</code></td>
                      <td className="actions">
                        <button className="ghost" onClick={() => setViewing(s)}>View</button>
                        <button className="ghost" onClick={() => { setEditError(''); setEditor({ mode: 'edit', site: s, text: s.raw }) }}>Edit</button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </>
          )}
        </>
      )}

      {viewing && (
        <div className="modal-overlay" onClick={() => setViewing(null)}>
          <div className="modal wide" onClick={(e) => e.stopPropagation()}>
            <h3>{viewing.head || 'Global options'}</h3>
            <pre className="code-block">{viewing.raw}</pre>
            <div className="button-row" style={{ marginBottom: 0 }}><button className="ghost" onClick={() => setViewing(null)}>Close</button></div>
          </div>
        </div>
      )}

      {editor && (
        <div className="modal-overlay" onClick={() => !saving && setEditor(null)}>
          <div className="modal wide" onClick={(e) => e.stopPropagation()}>
            <h3>{editor.mode === 'add' ? 'Add a site' : editor.mode === 'file' ? 'Edit the whole Caddyfile' : `Edit ${editor.site.head || 'global options'}`}</h3>
            {editor.mode === 'file' && (
              <p className="callout">
                The section between the <code># BEGIN/END deployhelper managed sites</code> comments is regenerated from your apps
                and overwritten the next time one is published. Everything else is yours.
              </p>
            )}
            <textarea
              className="code-edit"
              value={editor.text}
              spellCheck={false}
              onChange={(e) => setEditor({ ...editor, text: e.target.value })}
              rows={editor.mode === 'file' ? 22 : 12}
            />
            {editError && <p className="error">{editError}</p>}
            <div className="button-row" style={{ marginBottom: 0 }}>
              <button onClick={save} disabled={saving}>{saving ? 'Checking with Caddy…' : 'Validate, save and reload'}</button>
              <button className="ghost" disabled={saving} onClick={() => setEditor(null)}>Cancel</button>
            </div>
          </div>
        </div>
      )}

      {backups && (
        <div className="modal-overlay" onClick={() => setBackups(null)}>
          <div className="modal wide" onClick={(e) => e.stopPropagation()}>
            <h3>Earlier Caddyfiles</h3>
            {backups.length === 0 ? (
              <p className="muted">No backups yet. One is saved every time a change is made here.</p>
            ) : (
              <table className="tool-table">
                <tbody>
                  {backups.map((b) => (
                    <tr key={b.name}>
                      <td><code>{b.time}</code></td>
                      <td className="muted">{b.size} bytes</td>
                      <td className="actions"><button className="ghost" onClick={() => restore(b)}>Restore</button></td>
                    </tr>
                  ))}
                </tbody>
              </table>
            )}
            <div className="button-row" style={{ marginBottom: 0 }}><button className="ghost" onClick={() => setBackups(null)}>Close</button></div>
          </div>
        </div>
      )}
      {prompt}
    </div>
  )
}
