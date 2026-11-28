interface ScreenshotProps {
  src: string
  alt: string
  width: number
  height: number
  url?: string
  className?: string
  priority?: boolean
}

// A real console screenshot inside a light browser frame.
export function Screenshot({ src, alt, width, height, url = '127.0.0.1:8099', className = '', priority = false }: ScreenshotProps) {
  return (
    <figure
      className={`border border-warm-line bg-white shadow-[0_24px_60px_-28px_rgba(28,25,23,0.25)] overflow-hidden ${className}`}
    >
      <div className="flex items-center gap-3 px-4 py-2.5 border-b border-warm-line bg-warm-section">
        <div className="flex items-center gap-1.5">
          <span className="w-2.5 h-2.5 rounded-full bg-warm-line" />
          <span className="w-2.5 h-2.5 rounded-full bg-warm-line" />
          <span className="w-2.5 h-2.5 rounded-full bg-warm-line" />
        </div>
        <span className="font-mono text-[11px] text-warm-subtle truncate">{url}</span>
      </div>
      {/* eslint-disable-next-line @next/next/no-img-element */}
      <img
        src={src}
        alt={alt}
        width={width}
        height={height}
        loading={priority ? 'eager' : 'lazy'}
        decoding="async"
        className="block w-full h-auto"
      />
    </figure>
  )
}
