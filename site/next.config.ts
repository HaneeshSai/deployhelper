import type { NextConfig } from 'next'

// A fully static site: it is uploaded to Cloudflare as plain files.
const nextConfig: NextConfig = {
  output: 'export',
  images: { unoptimized: true },
}

export default nextConfig
