import type { Metadata } from 'next'
import { Unbounded, Figtree, Geist_Mono } from 'next/font/google'
import './globals.css'

const unbounded = Unbounded({ subsets: ['latin'], variable: '--font-heading', display: 'swap' })
const figtree = Figtree({ subsets: ['latin'], variable: '--font-body', display: 'swap' })
const geistMono = Geist_Mono({ subsets: ['latin'], variable: '--font-code', display: 'swap' })

export const metadata: Metadata = {
  title: {
    default: "deployhelper: push your code, it's live on your own server",
    template: '%s · deployhelper',
  },
  description:
    'A free, open source deploy panel for your own VPS. Frontends, backends, domains, HTTPS and PostgreSQL from one dashboard, deployed on every push. No Docker.',
  metadataBase: new URL('https://deployhelper.haneesh.site'),
  openGraph: {
    title: "Push your code. It's live.",
    description:
      'A free, open source deploy panel for your own VPS. Frontends, backends, domains, HTTPS and PostgreSQL. No Docker.',
    url: '/',
    siteName: 'deployhelper',
    images: [{ url: '/og.png', width: 1200, height: 630, alt: 'The deployhelper console after a deploy' }],
    type: 'website',
  },
  twitter: { card: 'summary_large_image', images: ['/og.png'] },
}

export default function RootLayout({ children }: { children: React.ReactNode }) {
  return (
    <html
      lang="en"
      className={`${unbounded.variable} ${figtree.variable} ${geistMono.variable}`}
    >
      <body className="bg-cream text-ink font-sans antialiased">{children}</body>
    </html>
  )
}
