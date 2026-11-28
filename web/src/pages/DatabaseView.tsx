import { useCallback, useEffect, useState, type FormEvent } from 'react'
import { Link, useParams } from 'react-router-dom'
import { pg } from '../api'
import { fmtBytes } from '../format'
import type { PgColumnDef, PgResult, PgRows, PgTable, PgTableInfo } from '../types'
import ResultTable from '../components/ResultTable'

// Must match the allow-list in agent/internal/pgadmin/pgadmin.go.
const COLUMN_TYPES = [
  'text', 'varchar(255)', 'integer', 'bigint', 'smallint', 'serial', 'bigserial', 'boolean',
  'numeric', 'real', 'double precision', 'date', 'timestamp', 'timestamptz', 'uuid', 'json',
  'jsonb', 'bytea',
]

const PAGE_SIZE = 50
const tableLabel = (t: { schema: string; name: string }) =>
  t.schema === 'public' ? t.name : `${t.schema}.${t.name}`

export default function DatabaseView() {
  const { db = '' } = useParams()
  const [tab, setTab] = useState<'tables' | 'sql'>('tables')
  const [tables, setTables] = useState<PgTable[]>([])
  const [selected, setSelected] = useState<PgTable | null>(null)
  const [creating, setCreating] = useState(false)
  const [error, setError] = useState('')

  const loadTables = useCallback(async () => {
    try {
      setTables(await pg.tables(db))
      setError('')
    } catch (err) {
      setError((err as Error).message)
    }
  }, [db])

  useEffect(() => {
    loadTables()
  }, [loadTables])

  return (
    <div>
      <p className="muted" style={{ marginBottom: 4 }}>
        <Link to="/databases" className="link">Databases</Link> /
      </p>
      <h1>{db}</h1>
      {error && <p className="error">{error}</p>}

      <div className="tabs">
        <button className={tab === 'tables' ? 'tab active' : 'tab'} onClick={() => setTab('tables')}>
          Tables
        </button>
        <button className={tab === 'sql' ? 'tab active' : 'tab'} onClick={() => setTab('sql')}>
          SQL editor
        </button>
      </div>

      {tab === 'sql' ? (
        <SqlEditor db={db} onRan={loadTables} />
      ) : (
        <div className="explorer">
          <div className="table-list">
            <div className="row-between" style={{ marginBottom: 8 }}>
              <span className="label-small">Tables</span>
              <button
                className="ghost"
                onClick={() => {
                  setCreating(true)
                  setSelected(null)
                }}
              >
                + New
              </button>
            </div>
            {tables.length === 0 && <p className="muted">No tables yet.</p>}
            {tables.map((t) => (
              <button
                key={`${t.schema}.${t.name}`}
                className={
                  selected?.schema === t.schema && selected?.name === t.name ? 'table-item active' : 'table-item'
                }
                onClick={() => {
                  setSelected(t)
                  setCreating(false)
                }}
              >
                <span>{tableLabel(t)}</span>
                {t.kind !== 'table' && <span className="tag">{t.kind === 'view' ? 'view' : 'mat. view'}</span>}
              </button>
            ))}
          </div>

          <div className="table-main">
            {creating ? (
              <NewTable
                db={db}
                onCancel={() => setCreating(false)}
                onCreated={async (schema, name) => {
                  await loadTables()
                  setCreating(false)
                  const fresh = await pg.tables(db)
                  setSelected(fresh.find((t) => t.schema === schema && t.name === name) ?? null)
                }}
              />
            ) : selected ? (
              <TableView
                key={`${selected.schema}.${selected.name}`}
                db={db}
                table={selected}
                onDropped={async () => {
                  setSelected(null)
                  await loadTables()
                }}
              />
            ) : (
              <p className="muted">Pick a table on the left, or create one.</p>
            )}
          </div>
        </div>
      )}
    </div>
  )
}

function TableView({
  db,
  table,
  onDropped,
}: {
  db: string
  table: PgTable
  onDropped: () => void
}) {
  const [view, setView] = useState<'data' | 'structure'>('data')
  const [page, setPage] = useState(0)
  const [sort, setSort] = useState<{ column: string; desc: boolean } | undefined>()
  const [rows, setRows] = useState<PgRows | null>(null)
  const [info, setInfo] = useState<PgTableInfo | null>(null)
  const [error, setError] = useState('')
  const [nonce, setNonce] = useState(0)

  useEffect(() => {
    let cancelled = false
    pg.rows(db, table.schema, table.name, {
      limit: PAGE_SIZE,
      offset: page * PAGE_SIZE,
      sort: sort?.column,
      desc: sort?.desc,
    })
      .then((r) => !cancelled && (setRows(r), setError('')))
      .catch((err) => !cancelled && setError((err as Error).message))
    return () => {
      cancelled = true
    }
  }, [db, table, page, sort, nonce])

  useEffect(() => {
    if (view !== 'structure') return
    pg.tableInfo(db, table.schema, table.name).then(setInfo).catch((err) => setError((err as Error).message))
  }, [view, db, table])

  function toggleSort(column: string) {
    setPage(0)
    setSort((s) => (s?.column === column ? { column, desc: !s.desc } : { column, desc: false }))
  }

  async function drop() {
    const typed = prompt(`This permanently deletes the table "${tableLabel(table)}" and its rows.\nType the table name to confirm:`)
    if (typed !== table.name) return
    try {
      await pg.dropTable(db, table.schema, table.name)
      onDropped()
    } catch (err) {
      setError((err as Error).message)
    }
  }

  const total = rows?.total ?? -1
  const from = rows && rows.rows.length ? page * PAGE_SIZE + 1 : 0
  const to = page * PAGE_SIZE + (rows?.rows.length ?? 0)
  const hasNext = total >= 0 ? to < total : (rows?.rows.length ?? 0) === PAGE_SIZE

  return (
    <div>
      <div className="row-between">
        <h2 style={{ margin: 0 }}>{tableLabel(table)}</h2>
        <div className="row" style={{ margin: 0 }}>
          <button className="ghost" onClick={() => setNonce((n) => n + 1)}>
            Refresh
          </button>
          {table.kind === 'table' && (
            <button className="danger" onClick={drop}>
              Drop table
            </button>
          )}
        </div>
      </div>
      <p className="muted">
        {table.kind} · {fmtBytes(table.sizeBytes)}
        {total >= 0 && ` · ${total} row${total === 1 ? '' : 's'}`}
      </p>
      {error && <p className="error">{error}</p>}

      <div className="tabs">
        <button className={view === 'data' ? 'tab active' : 'tab'} onClick={() => setView('data')}>
          Data
        </button>
        <button className={view === 'structure' ? 'tab active' : 'tab'} onClick={() => setView('structure')}>
          Structure
        </button>
      </div>

      {view === 'data' ? (
        rows && (
          <>
            <ResultTable result={rows} sort={sort} onSort={toggleSort} />
            <div className="row" style={{ marginTop: 8 }}>
              <button className="ghost" disabled={page === 0} onClick={() => setPage((p) => p - 1)}>
                ← Prev
              </button>
              <button className="ghost" disabled={!hasNext} onClick={() => setPage((p) => p + 1)}>
                Next →
              </button>
              <span className="muted" style={{ alignSelf: 'center' }}>
                {rows.rows.length ? `${from}–${to}${total >= 0 ? ` of ${total}` : ''}` : ''}
              </span>
            </div>
          </>
        )
      ) : (
        info && (
          <>
            <table className="tool-table" style={{ marginTop: 0 }}>
              <thead>
                <tr>
                  <th>Column</th>
                  <th>Type</th>
                  <th>Nullable</th>
                  <th>Default</th>
                  <th>Key</th>
                </tr>
              </thead>
              <tbody>
                {info.columns.map((c) => (
                  <tr key={c.name}>
                    <td>{c.name}</td>
                    <td className="muted">{c.type}</td>
                    <td className="muted">{c.nullable ? 'yes' : 'no'}</td>
                    <td className="muted">{c.default || '—'}</td>
                    <td>{c.primaryKey && <span className="badge badge-ok">primary</span>}</td>
                  </tr>
                ))}
              </tbody>
            </table>
            {info.indexes.length > 0 && (
              <>
                <h2>Indexes</h2>
                {info.indexes.map((ix) => (
                  <p key={ix.name} style={{ margin: '0 0 6px' }}>
                    <code>{ix.definition}</code>
                  </p>
                ))}
              </>
            )}
          </>
        )
      )}
    </div>
  )
}

function NewTable({
  db,
  onCancel,
  onCreated,
}: {
  db: string
  onCancel: () => void
  onCreated: (schema: string, name: string) => void
}) {
  const blank = (): PgColumnDef => ({ name: '', type: 'text', notNull: false, primaryKey: false, default: '' })
  const [name, setName] = useState('')
  const [schema, setSchema] = useState('public')
  const [cols, setCols] = useState<PgColumnDef[]>([
    { name: 'id', type: 'bigserial', notNull: false, primaryKey: true, default: '' },
    blank(),
  ])
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  const update = (i: number, patch: Partial<PgColumnDef>) =>
    setCols((cs) => cs.map((c, j) => (j === i ? { ...c, ...patch } : c)))

  async function submit(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      await pg.createTable(db, schema, name, cols.filter((c) => c.name.trim() !== ''))
      onCreated(schema, name)
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setBusy(false)
    }
  }

  return (
    <form onSubmit={submit}>
      <h2 style={{ marginTop: 0 }}>New table</h2>
      <div className="row">
        <input value={schema} onChange={(e) => setSchema(e.target.value)} style={{ maxWidth: 140 }} aria-label="Schema" />
        <input value={name} onChange={(e) => setName(e.target.value)} placeholder="table_name" aria-label="Table name" required />
      </div>

      <table className="tool-table" style={{ marginTop: 0 }}>
        <thead>
          <tr>
            <th>Column</th>
            <th>Type</th>
            <th>Not null</th>
            <th>Primary key</th>
            <th>Default</th>
            <th></th>
          </tr>
        </thead>
        <tbody>
          {cols.map((c, i) => (
            <tr key={i}>
              <td><input value={c.name} onChange={(e) => update(i, { name: e.target.value })} placeholder="column_name" /></td>
              <td>
                <select value={c.type} onChange={(e) => update(i, { type: e.target.value })}>
                  {COLUMN_TYPES.map((t) => (
                    <option key={t}>{t}</option>
                  ))}
                </select>
              </td>
              <td><input type="checkbox" checked={c.notNull || c.primaryKey} disabled={c.primaryKey} onChange={(e) => update(i, { notNull: e.target.checked })} /></td>
              <td><input type="checkbox" checked={c.primaryKey} onChange={(e) => update(i, { primaryKey: e.target.checked })} /></td>
              <td><input value={c.default} onChange={(e) => update(i, { default: e.target.value })} placeholder="now()" /></td>
              <td>
                <button type="button" className="ghost" onClick={() => setCols((cs) => cs.filter((_, j) => j !== i))}>
                  ✕
                </button>
              </td>
            </tr>
          ))}
        </tbody>
      </table>

      {error && <p className="error" style={{ marginTop: 10 }}>{error}</p>}
      <div className="button-row">
        <button type="button" className="ghost" onClick={() => setCols((cs) => [...cs, blank()])}>
          + Add column
        </button>
        <button type="submit" disabled={busy}>
          {busy ? 'Creating…' : 'Create table'}
        </button>
        <button type="button" className="ghost" onClick={onCancel}>
          Cancel
        </button>
      </div>
    </form>
  )
}

function SqlEditor({ db, onRan }: { db: string; onRan: () => void }) {
  const [sql, setSql] = useState('SELECT now();')
  const [results, setResults] = useState<PgResult[] | null>(null)
  const [error, setError] = useState('')
  const [running, setRunning] = useState(false)

  async function run() {
    setRunning(true)
    setError('')
    try {
      setResults(await pg.query(db, sql))
      onRan()
    } catch (err) {
      setError((err as Error).message)
      setResults(null)
    } finally {
      setRunning(false)
    }
  }

  return (
    <div>
      <textarea
        className="sql-input"
        value={sql}
        onChange={(e) => setSql(e.target.value)}
        onKeyDown={(e) => {
          if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
            e.preventDefault()
            run()
          }
        }}
        rows={8}
        spellCheck={false}
        placeholder="SELECT * FROM my_table;"
      />
      <div className="row" style={{ marginTop: 8 }}>
        <button onClick={run} disabled={running || !sql.trim()}>
          {running ? 'Running…' : 'Run'}
        </button>
        <span className="muted" style={{ alignSelf: 'center' }}>
          Ctrl/⌘ + Enter. Statements run one at a time and stop at the first error.
        </span>
      </div>
      {error && <p className="error">{error}</p>}
      {results?.map((r, i) => (
        <div key={i} style={{ marginTop: 14 }}>
          {results.length > 1 && <p className="label-small" style={{ marginBottom: 6 }}>Statement {i + 1}</p>}
          <ResultTable result={r} />
        </div>
      ))}
    </div>
  )
}
