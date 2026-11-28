export function Logo({ size = 30 }: { size?: number }) {
  return (
    <div className="flex items-center gap-2.5">
      <div
        className="rounded-[7px] bg-[#4f46e5] flex items-center justify-center shrink-0"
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
      <span className="font-mono font-bold text-[15px] text-ink tracking-tight">deployhelper</span>
    </div>
  )
}
