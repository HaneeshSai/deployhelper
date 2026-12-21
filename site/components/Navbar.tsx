'use client'

import { useEffect, useState } from 'react'
import { Logo } from '@/components/Logo'
import { GITHUB_URL } from '@/lib/links'

const navLinks = [
  { href: '#projects', label: 'Features' },
  { href: '#tour', label: 'Tour' },
  { href: '#compare', label: 'Compare' },
  { href: '#faq', label: 'FAQ' },
]

export function Navbar() {
  const [scrolled, setScrolled] = useState(false)
  const [open, setOpen] = useState(false)

  useEffect(() => {
    const onScroll = () => setScrolled(window.scrollY > 12)
    onScroll()
    window.addEventListener('scroll', onScroll, { passive: true })
    return () => window.removeEventListener('scroll', onScroll)
  }, [])

  useEffect(() => {
    if (!open) return
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && setOpen(false)
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [open])

  return (
    <header
      className={`fixed inset-x-0 top-0 z-50 transition-[background-color,box-shadow] duration-500 ${
        open ? 'bg-cream' : scrolled ? 'bg-cream/85 shadow-[0_1px_0_rgba(17,17,16,0.06)] backdrop-blur-lg' : ''
      }`}
    >
      <nav aria-label="Main" className="container-x flex h-[4.5rem] items-center justify-between gap-4">
        <a href="#top" aria-label="deployhelper, back to top" className="rounded-full">
          <Logo size={34} />
        </a>

        <ul className="hidden items-center gap-1 rounded-full bg-card/70 p-1.5 ring-1 ring-ink/[0.07] backdrop-blur md:flex">
          {navLinks.map((l) => (
            <li key={l.href}>
              <a
                href={l.href}
                className="block rounded-full px-4 py-2 text-[0.9375rem] font-medium text-ink-2 transition-colors hover:bg-cream-2 hover:text-ink"
              >
                {l.label}
              </a>
            </li>
          ))}
        </ul>

        <div className="hidden items-center gap-2 md:flex">
          <a href={GITHUB_URL} className="pill pill-outline">
            GitHub
          </a>
          <a href="#install" className="pill pill-ink">
            Install
          </a>
        </div>

        <button
          type="button"
          onClick={() => setOpen(!open)}
          aria-expanded={open}
          aria-label={open ? 'Close menu' : 'Open menu'}
          className="flex h-11 w-11 items-center justify-center rounded-full bg-ink text-cream md:hidden"
        >
          <svg width="18" height="18" viewBox="0 0 18 18" fill="none" aria-hidden="true">
            <path
              d={open ? 'M4 4l10 10M14 4L4 14' : 'M2 6h14M2 12h14'}
              stroke="currentColor"
              strokeWidth="2"
              strokeLinecap="round"
            />
          </svg>
        </button>
      </nav>

      {open && (
        <div className="container-x flex flex-col gap-1 pb-6 md:hidden">
          {navLinks.map((l) => (
            <a key={l.href} href={l.href} onClick={() => setOpen(false)} className="py-2.5 font-display text-2xl font-semibold tracking-[-0.04em]">
              {l.label}
            </a>
          ))}
          <div className="mt-4 flex gap-2">
            <a href="#install" onClick={() => setOpen(false)} className="pill pill-ink flex-1">
              Install
            </a>
            <a href={GITHUB_URL} className="pill pill-outline flex-1">
              GitHub
            </a>
          </div>
        </div>
      )}
    </header>
  )
}
