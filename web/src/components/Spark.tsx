type Series = { values: number[]; color: string }

// A tiny area chart. All series share one scale so they can be compared.
export default function Spark({
  series,
  max,
  height = 48,
}: {
  series: Series[]
  max?: number
  height?: number
}) {
  const W = 200
  const longest = Math.max(...series.map((s) => s.values.length), 2)
  const top = max ?? Math.max(1, ...series.flatMap((s) => s.values))
  const x = (i: number, n: number) => (n <= 1 ? 0 : (i / (n - 1)) * W)
  const y = (v: number) => height - 2 - (Math.min(v, top) / top) * (height - 4)

  return (
    <svg viewBox={`0 0 ${W} ${height}`} preserveAspectRatio="none" className="spark" style={{ height }} aria-hidden>
      {series.map((s, k) => {
        if (s.values.length < 2) return null
        const pts = s.values.map((v, i) => `${x(i, longest).toFixed(1)},${y(v).toFixed(1)}`)
        const lastX = x(s.values.length - 1, longest).toFixed(1)
        return (
          <g key={k}>
            <polygon points={`0,${height} ${pts.join(' ')} ${lastX},${height}`} fill={s.color} opacity="0.12" />
            <polyline points={pts.join(' ')} fill="none" stroke={s.color} strokeWidth="1.5" vectorEffect="non-scaling-stroke" />
          </g>
        )
      })}
    </svg>
  )
}
