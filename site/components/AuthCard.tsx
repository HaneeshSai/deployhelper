import Link from 'next/link'
import { Logo } from '@/components/Logo'

interface AuthCardProps {
  title: string
  sub: string
  footerText: string
  footerLink: { href: string; label: string }
  wide?: boolean
  children: React.ReactNode
}

export function AuthCard({ title, sub, footerText, footerLink, wide, children }: AuthCardProps) {
  return (
    <div className={`auth-card ${wide ? 'max-w-[560px]' : ''}`}>
      <Link href="/" className="flex justify-center mb-[22px]">
        <Logo />
      </Link>
      <h1 className="font-heading text-[17px] font-bold text-center mb-[3px] tracking-[-0.01em]">
        {title}
      </h1>
      <p className="text-[13px] text-warm-muted text-center mb-[22px] font-light">{sub}</p>

      {children}

      <p className="text-center text-[13px] text-warm-muted mt-4">
        {footerText}{' '}
        <Link href={footerLink.href} className="text-accent hover:underline">
          {footerLink.label}
        </Link>
      </p>
    </div>
  )
}
