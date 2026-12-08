import type { PartKind } from '../types'

// The icon of a project part: a browser window for a frontend, a server for a backend, a
// package for a shared library that is only built.
export default function PartIcon({ kind }: { kind: PartKind | 'skip' | string }) {
  return (
    <span className={`kind-icon kind-${kind}`} aria-hidden>
      {kind === 'frontend' ? (
        <svg viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round">
          <rect x="2.5" y="3.5" width="15" height="13" rx="2" />
          <path d="M2.5 7.5h15M5 5.5h.01M7 5.5h.01" />
        </svg>
      ) : kind === 'backend' ? (
        <svg viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round">
          <rect x="3" y="3" width="14" height="5.5" rx="1.5" />
          <rect x="3" y="11.5" width="14" height="5.5" rx="1.5" />
          <path d="M6 5.75h.01M6 14.25h.01M9 5.75h5M9 14.25h5" />
        </svg>
      ) : kind === 'build' ? (
        <svg viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round">
          <path d="M10 2.5l7 3.5v8l-7 3.5-7-3.5V6z" />
          <path d="M3 6l7 3.5L17 6M10 9.5v8" />
        </svg>
      ) : (
        <svg viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round">
          <path d="M3 6.5a2 2 0 0 1 2-2h3l2 2h5a2 2 0 0 1 2 2V14a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z" />
        </svg>
      )}
    </span>
  )
}

export const KIND_LABEL: Record<string, string> = {
  frontend: 'Frontend',
  backend: 'Backend',
  build: 'Build only',
  skip: 'Skip',
}
