'use client'

import { useEffect } from 'react'

// Slides [data-reveal] elements in as they scroll into view. Only elements still below the fold
// are ever hidden, and only once this has run, so the page is complete without JavaScript.
export function Reveal() {
  useEffect(() => {
    if (window.matchMedia('(prefers-reduced-motion: reduce)').matches) return
    const observer = new IntersectionObserver(
      (entries) => {
        for (const e of entries) {
          if (!e.isIntersecting) continue
          e.target.classList.remove('is-waiting')
          observer.unobserve(e.target)
        }
      },
      { threshold: 0.08 },
    )
    const waiting = [...document.querySelectorAll('[data-reveal]')].filter(
      (el) => el.getBoundingClientRect().top > window.innerHeight,
    )
    waiting.forEach((el) => {
      el.classList.add('is-waiting')
      observer.observe(el)
    })
    return () => {
      observer.disconnect()
      waiting.forEach((el) => el.classList.remove('is-waiting'))
    }
  }, [])
  return null
}
