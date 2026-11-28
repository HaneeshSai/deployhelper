interface ScreenshotProps {
  label: string
  className?: string
  tall?: boolean
}

export function Screenshot({ label, className = '', tall = false }: ScreenshotProps) {
  return (
    <div
      className={`relative border border-dashed border-warm-line bg-warm-section flex flex-col ${
        tall ? 'min-h-[480px]' : 'min-h-[340px]'
      } ${className}`}
    >
      <div className="flex items-center gap-1.5 px-4 py-3 border-b border-warm-line">
        <span className="w-2.5 h-2.5 rounded-full bg-warm-line" />
        <span className="w-2.5 h-2.5 rounded-full bg-warm-line" />
        <span className="w-2.5 h-2.5 rounded-full bg-warm-line" />
      </div>

      <div className="flex-1 flex flex-col items-center justify-center gap-4 p-10">
        <svg
          width="28"
          height="28"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          strokeWidth="1"
          strokeLinecap="round"
          strokeLinejoin="round"
          className="text-warm-line"
        >
          <rect x="2" y="3" width="20" height="14" rx="1" />
          <path d="M8 21h8M12 17v4" />
        </svg>
        <p className="label-small text-center leading-relaxed max-w-[240px]">{label}</p>
      </div>
    </div>
  )
}
