import type { PgResult } from '../types'

type Sort = { column: string; desc: boolean }

export default function ResultTable({
  result,
  sort,
  onSort,
}: {
  result: PgResult
  sort?: Sort
  onSort?: (column: string) => void
}) {
  if (result.error) return <div className="sql-error">{result.error}</div>

  if (result.columns.length === 0) {
    return (
      <p className="muted">
        <code>{result.command || 'OK'}</code> · {result.rowCount} row{result.rowCount === 1 ? '' : 's'}{' '}
        affected · {result.durationMs} ms
      </p>
    )
  }

  return (
    <div>
      <div className="grid-wrap">
        <table className="grid">
          <thead>
            <tr>
              {result.columns.map((c) => (
                <th
                  key={c}
                  className={onSort ? 'sortable' : undefined}
                  onClick={onSort ? () => onSort(c) : undefined}
                >
                  {c}
                  {sort?.column === c && <span className="sort-arrow">{sort.desc ? ' ↓' : ' ↑'}</span>}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {result.rows.map((row, i) => (
              <tr key={i}>
                {row.map((cell, j) => (
                  <td key={j} title={cell ?? undefined}>
                    {cell === null ? <em className="null">NULL</em> : cell}
                  </td>
                ))}
              </tr>
            ))}
            {result.rows.length === 0 && (
              <tr>
                <td colSpan={result.columns.length} className="muted">
                  No rows.
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>
      <p className="muted" style={{ marginTop: 6 }}>
        {result.truncated
          ? `Showing the first ${result.rows.length} of ${result.rowCount} rows`
          : `${result.rowCount} row${result.rowCount === 1 ? '' : 's'}`}{' '}
        · {result.durationMs} ms
      </p>
    </div>
  )
}
