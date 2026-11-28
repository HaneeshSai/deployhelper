import type { Metadata } from 'next'
import { Space_Grotesk, DM_Sans, JetBrains_Mono } from 'next/font/google'
import './globals.css'

const spaceGrotesk = Space_Grotesk({
  subsets: ['latin'],
  variable: '--font-heading',
  weight: ['400', '500', '600', '700'],
  display: 'swap',
})

const dmSans = DM_Sans({
  subsets: ['latin'],
  variable: '--font-body',
  weight: ['300', '400', '500'],
  display: 'swap',
})

const jetbrainsMono = JetBrains_Mono({
  subsets: ['latin'],
  variable: '--font-code',
  weight: ['400', '500'],
  display: 'swap',
})

export const metadata: Metadata = {
  title: {
    default: 'deployhelper — Deploy to any VPS, without the SSH ritual.',
    template: '%s · deployhelper',
  },
  description:
    'A self-hosted deploy panel for cheap VPS boxes. Install runtimes, generate systemd services, link domains and auto-deploy on push — no Docker.',
  metadataBase: new URL('https://deployhelper.haneesh.site'),
  openGraph: {
    title: 'deployhelper — Your VPS, deployed like a platform.',
    description:
      'Install runtimes, generate systemd services, link domains, manage Postgres and auto-deploy on push. No Docker.',
    url: '/',
    siteName: 'deployhelper',
    images: [{ url: '/og.png', width: 1200, height: 630, alt: 'The deployhelper console streaming a live deploy' }],
    type: 'website',
  },
  twitter: { card: 'summary_large_image', images: ['/og.png'] },
}

export default function RootLayout({ children }: { children: React.ReactNode }) {
  return (
    <html
      lang="en"
      className={`${spaceGrotesk.variable} ${dmSans.variable} ${jetbrainsMono.variable}`}
    >
      <body className="bg-cream text-ink font-sans antialiased">{children}</body>
    </html>
  )
}
