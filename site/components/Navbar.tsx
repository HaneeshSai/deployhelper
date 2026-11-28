'use client'

import Link from 'next/link'
import { useState, useEffect } from 'react'
import { Logo } from '@/components/Logo'

const navLinks = [
  { href: '/#features', label: 'Features' },
  { href: '/#tour', label: 'Tour' },
  { href: '/#how-it-works', label: 'How it works' },
  { href: '/#faq', label: 'FAQ' },
]

export function Navbar() {
  const [scrolled, setScrolled] = useState(false)
  const [open, setOpen] = useState(false)

  useEffect(() => {
    const handler = () => setScrolled(window.scrollY > 32)
    handler()
    window.addEventListener('scroll', handler, { passive: true })
    return () => window.removeEventListener('scroll', handler)
  }, [])

  return (
    <header
      className={`fixed top-0 inset-x-0 z-50 transition-all duration-200 ${
        scrolled ? 'bg-cream/95 backdrop-blur-sm border-b border-warm-line' : 'bg-transparent'
      }`}
    >
      <div className="max-w-7xl mx-auto px-8 h-14 flex items-center justify-between">
        <Link href="/">
          <Logo />
        </Link>

        <nav className="hidden md:flex items-center gap-8">
          {navLinks.map((link) => (
            <Link
              key={link.href}
              href={link.href}
              className="text-[13px] text-warm-muted hover:text-ink transition-colors duration-150"
            >
              {link.label}
            </Link>
          ))}
        </nav>

        <div className="hidden md:flex items-center gap-4">
          <Link href="/#install" className="btn-primary">
            Install
          </Link>
        </div>

        <button
          onClick={() => setOpen(!open)}
          className="md:hidden text-warm-muted hover:text-ink transition-colors p-1"
          aria-label="Toggle menu"
        >
          {open ? (
            <svg width="18" height="18" viewBox="0 0 18 18" fill="none">
              <path d="M2 2l14 14M16 2L2 16" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" />
            </svg>
          ) : (
            <svg width="18" height="18" viewBox="0 0 18 18" fill="none">
              <path d="M2 5h14M2 9h14M2 13h14" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" />
            </svg>
          )}
        </button>
      </div>

      {open && (
        <div className="md:hidden border-t border-warm-line bg-cream px-8 py-6 flex flex-col gap-1">
          {navLinks.map((link) => (
            <Link
              key={link.href}
              href={link.href}
              onClick={() => setOpen(false)}
              className="text-sm py-2.5 border-b border-warm-line last:border-0 text-warm-muted"
            >
              {link.label}
            </Link>
          ))}
          <Link href="/#install" onClick={() => setOpen(false)} className="mt-5 btn-primary justify-center">
            Install
          </Link>
        </div>
      )}
    </header>
  )
}
