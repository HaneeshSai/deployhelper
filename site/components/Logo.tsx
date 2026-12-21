export function Logo({ size = 30 }: { size?: number }) {
  return (
    <div className="flex items-center gap-2.5">
      <div
        className="rounded-[0.65rem] bg-indigo flex items-center justify-center shrink-0"
        style={{ width: size, height: size }}
      >
        <svg width={size * 0.6} height={size * 0.6} viewBox="0 0 18 18" fill="none">
          <path
            d="M3 4l6 5-6 5"
            stroke="white"
            strokeWidth="2.2"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
          <path d="M10.5 14.5H15" stroke="white" strokeWidth="2.2" strokeLinecap="round" />
        </svg>
      </div>
      <span className="font-display text-[1.0625rem] font-semibold tracking-[-0.04em] text-ink">deployhelper</span>
    </div>
  )
}
