import Link from 'next/link'
import { Logo } from '@/components/Logo'

const linkClass = 'text-[13px] text-warm-muted hover:text-ink transition-colors'

export function Footer() {
  return (
    <footer className="border-t border-warm-line bg-cream">
      <div className="max-w-7xl mx-auto px-8 pt-16 pb-10">
        <div className="grid grid-cols-2 md:grid-cols-4 gap-10 lg:gap-20 mb-16">
          <div className="col-span-2 md:col-span-1">
            <div className="mb-4">
              <Logo size={28} />
            </div>
            <p className="text-warm-muted text-[13px] leading-relaxed max-w-[200px]">
              A deploy panel for cheap VPS boxes. No Docker.
            </p>
          </div>

          <div>
            <p className="label-small mb-5">Product</p>
            <ul className="space-y-3">
              <li><Link href="/#features" className={linkClass}>Features</Link></li>
              <li><Link href="/#tour" className={linkClass}>Tour</Link></li>
              <li><Link href="/#how-it-works" className={linkClass}>How it works</Link></li>
              <li><Link href="/#faq" className={linkClass}>FAQ</Link></li>
            </ul>
          </div>

          <div>
            <p className="label-small mb-5">Get it</p>
            <ul className="space-y-3">
              <li><Link href="/#install" className={linkClass}>Install command</Link></li>
              <li><a href="/install.sh" className={linkClass}>View install.sh</a></li>
            </ul>
          </div>

          <div>
            <p className="label-small mb-5">Stack</p>
            <ul className="space-y-3">
              {['Go', 'systemd', 'Caddy', 'PostgreSQL', 'SQLite', 'React'].map((tech) => (
                <li key={tech} className="text-[13px] text-warm-subtle">{tech}</li>
              ))}
            </ul>
          </div>
        </div>

        <div className="border-t border-warm-line pt-8 flex flex-col sm:flex-row items-start sm:items-center justify-between gap-3">
          <p className="label-small" style={{ color: '#c4bdb5' }}>
            © {new Date().getFullYear()} deployhelper · Self-hosted
          </p>
          <p className="label-small" style={{ color: '#d6d3d1' }}>
            Go · systemd · Caddy · PostgreSQL
          </p>
        </div>
      </div>
    </footer>
  )
}
