interface ScreenshotProps {
  /** File name in public/screens, without .webp. Every screen is 2160 x 1350. */
  name: string
  alt: string
  path?: string
  className?: string
}

// A real console screenshot in a browser frame. On phones it zooms past the console's sidebar
// so the text stays readable.
export function Screenshot({ name, alt, path = '', className = '' }: ScreenshotProps) {
  return (
    <figure className={`overflow-hidden rounded-[1.25rem] bg-white shadow-[0_30px_60px_-30px_rgba(17,17,16,0.5)] ring-1 ring-ink/10 ${className}`}>
      <div className="flex items-center gap-3 border-b border-ink/10 bg-cream px-4 py-3">
        <span className="flex gap-1.5" aria-hidden="true">
          <span className="h-2.5 w-2.5 rounded-full bg-tangerine" />
          <span className="h-2.5 w-2.5 rounded-full bg-butter" />
          <span className="h-2.5 w-2.5 rounded-full bg-green" />
        </span>
        <span className="truncate font-mono text-[12px] text-muted">localhost:8099{path}</span>
      </div>
      {/* eslint-disable-next-line @next/next/no-img-element */}
      <img
        src={`/screens/${name}.webp`}
        alt={alt}
        width={2160}
        height={1350}
        loading="lazy"
        decoding="async"
        className="ml-[-34%] block h-auto w-[205%] max-w-none sm:ml-0 sm:w-full"
      />
    </figure>
  )
}
