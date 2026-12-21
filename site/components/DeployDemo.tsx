'use client'

import { useCallback, useEffect, useRef, useState } from 'react'

const COLORS = [
  { name: 'lilac', bg: 'bg-lilac' },
  { name: 'tangerine', bg: 'bg-tangerine' },
  { name: 'mint', bg: 'bg-mint' },
  { name: 'butter', bg: 'bg-butter' },
  { name: 'pink', bg: 'bg-pink' },
] as const
type Color = (typeof COLORS)[number]

type Line = { text: string; tone?: 'cmd' | 'ok' }
const linesFor = (color: string): Line[] => [
  { text: '$ git fetch origin main', tone: 'cmd' },
  { text: `HEAD is now at a41c9e2 make it ${color}` },
  { text: '$ npm ci', tone: 'cmd' },
  { text: 'added 412 packages' },
  { text: 'packages/ui: built', tone: 'ok' },
  { text: 'apps/api: built', tone: 'ok' },
  { text: 'apps/storefront: built', tone: 'ok' },
  { text: '$ systemctl restart shop-api', tone: 'cmd' },
  { text: 'port 3001 is answering. Live.', tone: 'ok' },
]
const STEP_MS = 300

// Pick a colour, press the key, and the pretend shop on the right changes. It imitates what a
// real push does; nothing is sent anywhere.
export function DeployDemo() {
  const [picked, setPicked] = useState<Color>(COLORS[0])
  const [live, setLive] = useState<Color>(COLORS[0])
  const [pushed, setPushed] = useState<Color | null>(null)
  const [shown, setShown] = useState(0)
  const [version, setVersion] = useState(41)
  const touched = useRef(false)
  const timers = useRef<number[]>([])

  const running = pushed !== null && shown < linesFor('').length
  const done = pushed !== null && !running

  const push = useCallback((color: Color) => {
    timers.current.forEach((t) => window.clearTimeout(t))
    const total = linesFor(color.name).length
    const finish = () => {
      setShown(total)
      setLive(color)
      setVersion((v) => v + 1)
    }
    setPushed(color)
    setShown(0)
    if (window.matchMedia('(prefers-reduced-motion: reduce)').matches) {
      timers.current = [window.setTimeout(finish, 0)]
      return
    }
    timers.current = Array.from({ length: total }, (_, i) =>
      window.setTimeout(() => (i === total - 1 ? finish() : setShown(i + 1)), STEP_MS * (i + 1)),
    )
  }, [])

  // Plays once by itself, unless the visitor got there first.
  useEffect(() => {
    const t = window.setTimeout(() => {
      if (touched.current) return
      setPicked(COLORS[1])
      push(COLORS[1])
    }, 1400)
    return () => {
      window.clearTimeout(t)
      timers.current.forEach((x) => window.clearTimeout(x))
    }
  }, [push])

  return (
    <div className="dots-light rounded-[2.25rem] bg-night p-3 sm:rounded-[2.75rem] sm:p-6 lg:p-8">
      <div className="grid gap-3 sm:gap-4 lg:grid-cols-[1fr_1.15fr_1.15fr]">
        {/* 1. change something and push it */}
        <div className="flex flex-col justify-between gap-6 rounded-[1.75rem] bg-cream p-5 sm:p-6">
          <div>
            <p className="text-lg font-bold tracking-tight">1. Change the shop&rsquo;s colour</p>
            <div className="mt-4 flex flex-wrap gap-2.5" role="group" aria-label="Shop colour">
              {COLORS.map((c) => (
                <button
                  key={c.name}
                  type="button"
                  aria-label={c.name}
                  aria-pressed={picked.name === c.name}
                  onClick={() => {
                    touched.current = true
                    setPicked(c)
                  }}
                  className={`h-11 w-11 rounded-full transition-transform duration-300 ease-spring hover:scale-110 ${c.bg} ${
                    picked.name === c.name ? 'ring-[3px] ring-ink ring-offset-[3px] ring-offset-cream' : ''
                  }`}
                />
              ))}
            </div>
            <p className="mt-5 rounded-xl bg-cream-2 px-3.5 py-3 font-mono text-[13px]">
              &lt;Shop color=<b>&quot;{picked.name}&quot;</b> /&gt;
            </p>
          </div>
          <div>
            <p className="mb-4 text-lg font-bold tracking-tight">2. Push it</p>
            <button
              type="button"
              disabled={running}
              onClick={() => {
                touched.current = true
                push(picked)
              }}
              className={`keycap keycap-indigo w-full ${running ? 'is-down' : ''}`}
            >
              <span className="keycap-top">git push</span>
            </button>
          </div>
        </div>

        {/* 2. the deploy log */}
        <div className="order-3 flex min-h-[20rem] flex-col overflow-hidden rounded-[1.75rem] bg-[#0c0a1d] lg:order-none">
          <div className="flex items-center gap-2.5 border-b border-white/10 px-5 py-3.5 text-[13px] font-semibold text-cream">
            <span className={`h-2.5 w-2.5 rounded-full ${running ? 'animate-pulse bg-butter' : 'bg-green'}`} />
            <span aria-live="polite">{running ? 'Deploying…' : done ? 'Deployed' : 'Waiting for a push'}</span>
          </div>
          <div className="flex-1 space-y-1.5 px-5 py-4 font-mono text-[12.5px] leading-relaxed text-cream/75">
            {pushed === null && <p>Listening on /webhooks/shop</p>}
            {pushed !== null &&
              linesFor(pushed.name)
                .slice(0, shown)
                .map((l) => (
                  <p
                    key={l.text}
                    className={`demo-line ${l.tone === 'cmd' ? 'text-cream' : l.tone === 'ok' ? 'text-mint' : ''}`}
                  >
                    {l.text}
                  </p>
                ))}
          </div>
        </div>

        {/* 3. the site itself */}
        <div className="flex min-h-[20rem] flex-col overflow-hidden rounded-[1.75rem] bg-white">
          <div className="flex items-center justify-between gap-3 border-b border-ink/10 px-5 py-3.5 text-[13px]">
            <span className="truncate font-mono">https://shop.example.com</span>
            <span key={version} className="demo-pop shrink-0 rounded-full bg-lime px-2.5 py-0.5 font-semibold">
              v{version}
            </span>
          </div>
          <div key={live.name + version} className={`demo-wipe flex flex-1 flex-col justify-between p-6 ${live.bg}`}>
            <p className="font-display text-[1.75rem] leading-[1.05] font-semibold tracking-[-0.04em]">
              Lamps that
              <br />
              like you back.
            </p>
            <div className="flex items-end justify-between gap-4">
              <span className="rounded-full bg-ink px-5 py-2.5 text-sm font-semibold text-cream">Shop lamps</span>
              <svg viewBox="0 0 120 130" className="h-32 w-auto" aria-hidden="true">
                <path d="M38 12h44l24 52H14z" fill="#111110" />
                <path d="M57 64h6v48h-6z" fill="#111110" />
                <rect x="34" y="112" width="52" height="10" rx="5" fill="#111110" />
                <circle cx="60" cy="70" r="11" fill="#fff" />
              </svg>
            </div>
          </div>
        </div>
      </div>
      <p className="px-3 pt-4 pb-1 text-center text-sm text-cream/70">
        A little simulation. The real thing does this on your own server.
      </p>
    </div>
  )
}
