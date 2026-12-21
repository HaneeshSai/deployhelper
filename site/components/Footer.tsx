import { Logo } from '@/components/Logo'
import { GITHUB_URL } from '@/lib/links'

const links = [
  { href: '#tour', label: 'Tour' },
  { href: '#faq', label: 'FAQ' },
  { href: '/install.sh', label: 'Read install.sh' },
  { href: GITHUB_URL, label: 'GitHub' },
]

export function Footer() {
  return (
    <footer className="container-x flex flex-col gap-6 pt-4 pb-10 sm:flex-row sm:items-center sm:justify-between">
      <Logo size={30} />
      <ul className="flex flex-wrap gap-x-6 gap-y-2 text-[0.9375rem] font-medium text-ink-2">
        {links.map((l) => (
          <li key={l.label}>
            <a href={l.href} className="underline-offset-4 hover:text-ink hover:underline">
              {l.label}
            </a>
          </li>
        ))}
      </ul>
      <p className="text-[0.9375rem] text-muted">© {new Date().getFullYear()} deployhelper. MIT licensed.</p>
    </footer>
  )
}
