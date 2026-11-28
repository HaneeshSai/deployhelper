import { Screenshot } from '@/components/Screenshot'
import { FadeIn } from '@/components/FadeIn'
import { CopyCommand } from '@/components/CopyCommand'

const INSTALL_CMD =
  process.env.NEXT_PUBLIC_INSTALL_CMD ?? 'curl -fsSL https://deployhelper.haneesh.site/install.sh | sudo bash'

const featureList = [
  {
    name: 'One command, any distro',
    desc: 'Run the installer on a fresh VPS. Pick Ubuntu, Debian, Fedora, the RHEL family or Arch, and every install command switches to apt, dnf or pacman for you.',
  },
  {
    name: 'Runtimes on demand',
    desc: 'Node.js, Java, Go, Rust, Python, Bun, PostgreSQL, Caddy, nginx and a firewall — or your own install command. One click each, with the output streamed live instead of scrolling past in an SSH session.',
  },
  {
    name: 'Apps as systemd services',
    desc: 'Fill in a repo, a start command and a port, or pick the static preset. deployhelper writes the unit file, keeps env vars in an owner-only file, and starts, stops or restarts it from the app page. No Docker.',
  },
  {
    name: 'Private repos, safely',
    desc: 'A per-app SSH deploy key or an HTTPS token, checked with one "Test access" click. Tokens never touch a command line or .git/config.',
  },
  {
    name: 'Domains & HTTPS',
    desc: 'Link a domain as a backend, a static frontend, or both with /api on one domain. Caddy is validated, backed up and rolled back if a reload fails. Certificates are automatic.',
  },
  {
    name: 'Push to deploy',
    desc: 'Add one HMAC-verified GitHub webhook, on its own webhook domain if you like. Each push pulls the branch, runs your install and build commands, and restarts the service.',
  },
  {
    name: 'PostgreSQL built in',
    desc: 'Create databases and roles, get a ready connection string for an app, browse tables and run SQL — without leaving the dashboard.',
  },
  {
    name: 'Logs, metrics, terminal',
    desc: 'Every deploy is streamed live and kept on disk. Follow journalctl for any service, watch CPU, memory and ports, or open a terminal in the browser.',
  },
]

const steps = [
  {
    number: '01',
    title: 'Run one command',
    desc: 'On a fresh server. It installs the agent as a systemd service, plus git, Caddy, Node.js and PostgreSQL. Your distro is detected for you.',
  },
  {
    number: '02',
    title: 'Choose your distro',
    desc: 'Confirm what the server runs, then install Node, Postgres, Caddy and friends from the dashboard with live output.',
  },
  {
    number: '03',
    title: 'Add an app and push',
    desc: 'Register a repo, start the service, link a domain and add the webhook. From then on, a git push is a deploy.',
  },
]

export default function HomePage() {
  return (
    <>
      {/* Hero */}
      <section className="min-h-screen flex flex-col border-b border-warm-line">
        <div className="flex-1 flex items-center max-w-7xl mx-auto w-full px-8 pt-28 pb-16">
          <div className="grid grid-cols-1 lg:grid-cols-[1fr_300px] gap-16 xl:gap-28 w-full items-end">
            <div>
              <p className="label-small mb-10">
                Deploy Panel · systemd-native · Self-hosted
              </p>
              <h1 className="heading-display text-[clamp(3.2rem,7.5vw,6.5rem)] text-ink mb-10">
                Your VPS,<br />
                <span className="text-accent">deployed like</span><br />
                a platform.
              </h1>
              <p className="text-warm-muted text-[1.0625rem] leading-relaxed max-w-[480px] mb-12 font-sans font-light">
                Install runtimes, generate systemd services, link domains and auto-deploy on push —
                all from one dashboard with live logs. Built for the cheap VPS. No Docker.
              </p>
              <div className="flex items-center gap-8 flex-wrap">
                <a
                  href="#install"
                  className="group inline-flex items-center gap-3 text-ink text-[13px] font-medium"
                >
                  <span className="w-8 h-8 border border-ink flex items-center justify-center text-[12px] group-hover:bg-ink group-hover:text-cream transition-all duration-150">
                    →
                  </span>
                  Install it
                </a>
                <a
                  href="#features"
                  className="text-warm-muted text-[13px] hover:text-ink transition-colors"
                >
                  See what's included
                </a>
              </div>
            </div>

            <div className="lg:pb-1">
              {featureList.map((f, i) => (
                <div
                  key={f.name}
                  className="flex items-baseline gap-4 py-3.5 border-t border-warm-line last:border-b row-hover -mx-3 px-3 cursor-default group"
                >
                  <span className="label-small w-5 shrink-0">{String(i + 1).padStart(2, '0')}</span>
                  <span className="text-ink text-[13px] group-hover:text-accent transition-colors duration-150">
                    {f.name}
                  </span>
                </div>
              ))}
            </div>
          </div>
        </div>

        <div className="border-t border-warm-line px-8 py-4 max-w-7xl mx-auto w-full flex items-center justify-between">
          <div className="flex items-center gap-8 flex-wrap">
            {['Go', 'systemd', 'Caddy', 'PostgreSQL', 'Node.js', 'SQLite', 'WebSocket'].map((t) => (
              <span key={t} className="label-small">{t}</span>
            ))}
          </div>
          <span className="label-small hidden lg:block">apt · dnf · pacman</span>
        </div>
      </section>

      {/* Screenshot */}
      <FadeIn>
        <section className="border-b border-warm-line">
          <Screenshot label="[Screenshot: dashboard with live deploy log]" tall />
        </section>
      </FadeIn>

      {/* Features — editorial list */}
      <section id="features" className="border-b border-warm-line scroll-mt-14">
        <div className="max-w-7xl mx-auto px-8">
          <div className="py-16 flex items-baseline gap-6 border-b border-warm-line">
            <span className="label-small">01</span>
            <h2 className="heading-display text-[clamp(2.4rem,5vw,4rem)] text-ink">
              What&rsquo;s included
            </h2>
          </div>

          {featureList.map((feature, i) => (
            <FadeIn key={feature.name} delay={i * 50}>
              <div className="grid grid-cols-1 md:grid-cols-[auto_1fr_2fr] gap-6 md:gap-12 py-8 border-b border-warm-line row-hover -mx-8 px-8 cursor-default group">
                <span className="label-small md:pt-1 md:w-6">{String(i + 1).padStart(2, '0')}</span>
                <h3 className="text-ink font-sans font-medium text-[15px]">{feature.name}</h3>
                <p className="text-warm-muted text-[13px] leading-relaxed font-light">{feature.desc}</p>
              </div>
            </FadeIn>
          ))}
        </div>
      </section>

      {/* How it works */}
      <section id="how-it-works" className="bg-warm-section border-b border-warm-line scroll-mt-14">
        <div className="max-w-7xl mx-auto px-8 py-20">
          <div className="flex items-baseline gap-6 mb-16">
            <span className="label-small">02</span>
            <h2 className="heading-display text-[clamp(2.4rem,5vw,4rem)] text-ink">
              How it works
            </h2>
          </div>

          <div className="grid grid-cols-1 md:grid-cols-3">
            {steps.map((step, i) => (
              <FadeIn key={step.number} delay={i * 80}>
                <div className={`p-8 ${i < 2 ? 'md:border-r border-warm-line' : ''}`}>
                  <span className="section-number block mb-4" style={{ color: '#e7e5e4' }}>
                    {step.number}
                  </span>
                  <h3 className="font-sans font-medium text-ink text-[15px] mb-3">{step.title}</h3>
                  <p className="text-warm-muted text-[13px] leading-relaxed font-light">{step.desc}</p>
                </div>
              </FadeIn>
            ))}
          </div>

          <FadeIn>
            <div id="install" className="mt-12 scroll-mt-24">
              <CopyCommand command={INSTALL_CMD} />
              <p className="text-warm-muted text-[13px] font-light mt-3 leading-relaxed">
                Run it on a fresh Ubuntu, Debian, Fedora, Rocky, Alma or Arch server, as root. Then open the
                console with the SSH command it prints. Add <code>--tools=none</code> to skip the extras, or{' '}
                <code>--uninstall</code> to remove it again (your apps and data are kept).
              </p>
            </div>
          </FadeIn>
        </div>
      </section>

      {/* CTA */}
      <FadeIn>
        <section className="max-w-7xl mx-auto px-8 py-24 border-b border-warm-line">
          <div className="grid grid-cols-1 lg:grid-cols-[1fr_auto] gap-12 items-end">
            <div>
              <h2 className="heading-display text-[clamp(3rem,6vw,5.5rem)] text-ink mb-4">
                Stop SSH-ing in to deploy.
              </h2>
              <p className="text-warm-muted text-[15px] max-w-md font-light leading-relaxed">
                One install command, one dashboard. Your server, your data, and logs you can find
                when something breaks.
              </p>
            </div>
            <div className="flex flex-col sm:flex-row items-start gap-3 shrink-0">
              <a href="#install" className="btn-primary">
                Install it →
              </a>
            </div>
          </div>
        </section>
      </FadeIn>
    </>
  )
}
