'use client'

import { useRef, useState } from 'react'
import { Screenshot } from '@/components/Screenshot'

const STOPS = [
  {
    id: 'deploy',
    label: 'Deploys',
    bg: 'bg-lilac',
    title: 'Watch every deploy, line by line.',
    desc: 'The log streams live and is kept for later, next to each part of the project and whether it is running.',
    url: '/projects/shop',
    alt: 'A project page with a finished deploy log and its four parts running',
  },
  {
    id: 'domain',
    label: 'Domains',
    bg: 'bg-sky',
    title: 'A domain and HTTPS in one form.',
    desc: 'Type the domain and save. You get the exact DNS record to add, and Caddy handles the certificate.',
    url: '/apps/shop-api',
    alt: 'Publishing an API on a domain, with the DNS record to add',
  },
  {
    id: 'databases',
    label: 'Databases',
    bg: 'bg-mint',
    title: 'PostgreSQL without psql.',
    desc: 'One name, one click, a ready connection string. Browse tables and run SQL in the same place.',
    url: '/databases',
    alt: 'The databases page with the engines found on the server',
  },
  {
    id: 'logs',
    label: 'Logs',
    bg: 'bg-butter',
    title: 'Find out why it broke.',
    desc: 'Follow any app or service live. Filter it, pause it, download it. Warnings stand out as they arrive.',
    url: '/logs',
    alt: 'Live logs of an API with a highlighted warning',
  },
  {
    id: 'metrics',
    label: 'Metrics',
    bg: 'bg-pink',
    title: 'See which app ate your RAM.',
    desc: 'The last hour of CPU, memory, network and disk, plus memory and restarts for every app.',
    url: '/metrics',
    alt: 'CPU, memory, network and disk charts with per-app numbers',
  },
  {
    id: 'system',
    label: 'Runtimes',
    bg: 'bg-tangerine',
    title: 'Install Node, Java or Go in a click.',
    desc: 'It picks apt, dnf or pacman for your distro. Need something else? Add your own install command.',
    url: '/system',
    alt: 'The server overview listing installed and missing runtimes',
  },
]

export function Tour() {
  const [at, setAt] = useState(0)
  const stop = STOPS[at]

  // Fetch the other screens as soon as someone reaches for the keys, so switching never flashes.
  const warmed = useRef(false)
  const warm = () => {
    if (warmed.current) return
    warmed.current = true
    STOPS.forEach((s) => {
      new Image().src = `/screens/${s.id}.webp`
    })
  }

  return (
    <div
      onPointerEnter={warm}
      onFocus={warm}
      className={`rounded-[2.25rem] p-4 transition-colors duration-500 sm:rounded-[2.75rem] sm:p-8 lg:p-12 ${stop.bg}`}
    >
      <div className="flex flex-wrap gap-2 sm:gap-3" role="group" aria-label="Choose a screen">
        {STOPS.map((s, i) => (
          <button
            key={s.id}
            type="button"
            aria-pressed={i === at}
            onClick={() => setAt(i)}
            className={`keycap keycap-small ${i === at ? 'keycap-ink is-down' : 'keycap-card'}`}
          >
            <span className="keycap-top">{s.label}</span>
          </button>
        ))}
      </div>
      <div className="mt-8 grid gap-3 lg:grid-cols-2 lg:items-end lg:gap-10">
        <h3 className="font-display text-[clamp(1.6rem,3vw,2.5rem)] leading-[1.05] font-semibold tracking-[-0.035em]">{stop.title}</h3>
        <p className="max-w-[48ch] text-lg leading-relaxed text-ink/80">{stop.desc}</p>
      </div>
      <div key={stop.id} className="demo-drop mt-8">
        <Screenshot name={stop.id} alt={stop.alt} path={stop.url} />
      </div>
    </div>
  )
}
