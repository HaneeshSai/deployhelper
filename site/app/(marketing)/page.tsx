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

const stats = [
  { value: '1 GB', label: 'RAM is enough. Builds are sized to fit, and swap is added when the box has none.' },
  { value: '1', label: 'static Go binary on the server. Nothing else to keep alive.' },
  { value: '5', label: 'Linux families: Ubuntu, Debian, Fedora, Rocky/Alma and Arch, on amd64 or arm64.' },
  { value: '0', label: 'containers. Your apps run as plain systemd services you can still manage by hand.' },
]

const tour = [
  {
    tag: 'Domains',
    title: 'A domain and HTTPS in one form',
    desc: 'Pick how the app is served, type the domain, save. deployhelper writes the Caddy block, tells you the exact DNS record to add, and checks that it all answers.',
    points: [
      'Backend, static frontend, or frontend with /api on one domain',
      'Only its own marked section of your Caddyfile is touched',
      'caddy validate before every change, automatic restore if a reload fails',
    ],
    img: { src: '/screens/domain.webp', w: 2880, h: 1800, alt: 'Publishing an app on a domain, with the DNS record to add and the server IP' },
    url: '127.0.0.1:8099/apps/api',
  },
  {
    tag: 'Databases',
    title: 'PostgreSQL without psql',
    desc: 'Connect the Postgres already on the server with one click. Make a database and its owner for an app, and copy a ready connection string straight into its env vars.',
    points: [
      'Databases and roles, with password reset',
      'Browse tables, structure and rows; run SQL statement by statement',
      'System databases and roles are protected from accidental drops',
    ],
    img: { src: '/screens/databases.webp', w: 2880, h: 1800, alt: 'The databases page listing app databases and roles' },
    url: '127.0.0.1:8099/databases',
  },
  {
    tag: 'Metrics',
    title: 'See what the box is doing',
    desc: 'CPU, memory, network and disk for the last hour, plus memory, CPU and restarts for every app — read straight from /proc and systemd, no agent to install.',
    points: [
      'Spot the build that ate your RAM',
      'Per-app restarts show a crash loop at a glance',
      'Listening ports, marked public or local, on the Ports page',
    ],
    img: { src: '/screens/metrics.webp', w: 2880, h: 1120, alt: 'Server metrics with CPU, memory, network and disk charts and per-app stats' },
    url: '127.0.0.1:8099/metrics',
  },
  {
    tag: 'Logs',
    title: 'Logs you can actually find',
    desc: 'Follow journalctl for any app, the agent, Caddy or PostgreSQL, live in the browser. Filter, pause, download. Every deploy keeps its own full log too.',
    points: [
      'Warnings and errors highlighted as they arrive',
      'Shown right on the app page when a service is down',
      'An in-browser terminal for everything else',
    ],
    img: { src: '/screens/logs.webp', w: 2880, h: 1280, alt: 'Live journal output for an app with a highlighted warning' },
    url: '127.0.0.1:8099/logs',
  },
  {
    tag: 'System',
    title: 'Runtimes in one click',
    desc: 'See what the server has and install what it lacks, with the output streamed live. Add your own tools with their own install command when the catalog is not enough.',
    points: [
      'Distro detected from /etc/os-release, confirmed by you',
      'apt, dnf or pacman chosen automatically',
      'Go, Rust and Bun use their official installers everywhere',
    ],
    img: { src: '/screens/system.webp', w: 2880, h: 1800, alt: 'The system page with installed runtimes and tools' },
    url: '127.0.0.1:8099',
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
    title: 'Open the console',
    desc: 'Use the SSH tunnel command the installer prints, then confirm your distro and install whatever else your apps need.',
  },
  {
    number: '03',
    title: 'Add an app and push',
    desc: 'Register a repo, start the service, link a domain and add the webhook. From then on, a git push is a deploy.',
  },
]

const compare = [
  ['Install Node, Java, Postgres', 'Look up the right repo and commands for this distro', 'One click, output streamed live'],
  ['Keep an app running', 'Hand-write a systemd unit and an env file', 'Generated, with start, stop and restart buttons'],
  ['Put it on a domain', 'Edit the Caddyfile and hope the reload works', 'Validated, backed up, rolled back on failure'],
  ['Deploy a new commit', 'SSH in, git pull, build, restart', 'git push'],
  ['Find out why it broke', 'journalctl, grep, scroll', 'Live logs on the app page, every deploy kept'],
  ['Give an app a database', 'psql, CREATE ROLE, CREATE DATABASE, GRANT', 'One name, one click, a connection string'],
]

const faqs = [
  {
    q: 'What does the server need?',
    a: 'A fresh Ubuntu, Debian, Fedora, Rocky, Alma or Arch box, amd64 or arm64, and root. About 1 GB of RAM is fine: on servers under 2 GB with no swap, the installer adds a 2 GB swap file (skip it with --no-swap).',
  },
  {
    q: 'Is the console open to the internet?',
    a: 'No. It listens on 127.0.0.1 only, and you reach it through the SSH tunnel the installer prints. For GitHub webhooks you can point one domain at the server; deployhelper then exposes only /webhooks/* through Caddy, never the rest of the panel.',
  },
  {
    q: 'Why no Docker?',
    a: 'On a small VPS, Docker’s memory and disk overhead hurts, and it adds a layer between you and your app. deployhelper runs apps as plain systemd services, so everything it sets up is something you could do — and inspect — by hand.',
  },
  {
    q: 'Will it break the Caddy sites I already have?',
    a: 'It only edits the section of the Caddyfile between its own BEGIN/END markers. Every change is checked with caddy validate first, the previous file is backed up, and it is restored automatically if Caddy refuses the reload.',
  },
  {
    q: 'Which languages can I deploy?',
    a: 'Presets for Node (with or without Prisma), Java, Go, Rust, Python, Bun and static frontends like Vite or React. Anything else works with your own install, build and start commands.',
  },
  {
    q: 'How do I update or remove it?',
    a: 'Run the same install command again to upgrade in place — apps, env vars and deploy keys are kept. Add --uninstall to remove deployhelper; your apps and data stay where they are.',
  },
]

export default function HomePage() {
  return (
    <>
      {/* Hero */}
      <section className="border-b border-warm-line">
        <div className="max-w-7xl mx-auto w-full px-8 pt-36 pb-16">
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
              <p className="text-warm-muted text-[1.0625rem] leading-relaxed max-w-[520px] mb-10 font-sans font-light">
                Install runtimes, generate systemd services, link domains, manage Postgres and
                auto-deploy on push — all from one dashboard with live logs. Built for the
                ₹175-a-month VPS. No Docker.
              </p>
              <div className="max-w-[560px] mb-8">
                <CopyCommand command={INSTALL_CMD} />
              </div>
              <div className="flex items-center gap-8 flex-wrap">
                <a
                  href="#tour"
                  className="group inline-flex items-center gap-3 text-ink text-[13px] font-medium"
                >
                  <span className="w-8 h-8 border border-ink flex items-center justify-center text-[12px] group-hover:bg-ink group-hover:text-cream transition-all duration-150">
                    →
                  </span>
                  Take the tour
                </a>
                <a href="#features" className="text-warm-muted text-[13px] hover:text-ink transition-colors">
                  See what&rsquo;s included
                </a>
              </div>
            </div>

            <div className="hidden lg:block lg:pb-1">
              {featureList.map((f, i) => (
                <a
                  key={f.name}
                  href="#features"
                  className="flex items-baseline gap-4 py-3.5 border-t border-warm-line last:border-b row-hover -mx-3 px-3 group"
                >
                  <span className="label-small w-5 shrink-0">{String(i + 1).padStart(2, '0')}</span>
                  <span className="text-ink text-[13px] group-hover:text-accent transition-colors duration-150">
                    {f.name}
                  </span>
                </a>
              ))}
            </div>
          </div>
        </div>

        {/* Hero screenshot */}
        <div className="max-w-7xl mx-auto px-8 pb-20">
          <FadeIn>
            <Screenshot
              src="/screens/deploy.webp"
              alt="An app page in the deployhelper console streaming a live deploy log"
              width={2880}
              height={1800}
              url="127.0.0.1:8099/apps/api"
              priority
            />
            <p className="label-small mt-4">
              A push to main: fetch, install, migrate, build, restart — streamed live and kept on disk.
            </p>
          </FadeIn>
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

      {/* Stats */}
      <section className="border-b border-warm-line bg-warm-section">
        <div className="max-w-7xl mx-auto grid grid-cols-2 lg:grid-cols-4">
          {stats.map((s, i) => (
            <FadeIn key={s.value + s.label} delay={i * 60}>
              <div
                className={`px-8 py-12 h-full border-warm-line ${i % 2 === 0 ? 'border-r' : 'lg:border-r'} ${
                  i < 2 ? 'border-b lg:border-b-0' : ''
                } ${i === 3 ? 'lg:border-r-0' : ''}`}
              >
                <p className="heading-display text-[clamp(2.6rem,4.5vw,3.75rem)] text-ink mb-3">{s.value}</p>
                <p className="text-warm-muted text-[13px] leading-relaxed font-light max-w-[240px]">{s.label}</p>
              </div>
            </FadeIn>
          ))}
        </div>
      </section>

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
            <FadeIn key={feature.name} delay={i * 40}>
              <div className="grid grid-cols-1 md:grid-cols-[auto_1fr_2fr] gap-6 md:gap-12 py-8 border-b border-warm-line last:border-b-0 row-hover -mx-8 px-8 cursor-default group">
                <span className="label-small md:pt-1 md:w-6">{String(i + 1).padStart(2, '0')}</span>
                <h3 className="text-ink font-sans font-medium text-[15px]">{feature.name}</h3>
                <p className="text-warm-muted text-[13px] leading-relaxed font-light">{feature.desc}</p>
              </div>
            </FadeIn>
          ))}
        </div>
      </section>

      {/* Tour */}
      <section id="tour" className="border-b border-warm-line scroll-mt-14">
        <div className="max-w-7xl mx-auto px-8">
          <div className="py-16 flex items-baseline gap-6 border-b border-warm-line">
            <span className="label-small">02</span>
            <h2 className="heading-display text-[clamp(2.4rem,5vw,4rem)] text-ink">
              A look inside
            </h2>
          </div>

          {tour.map((t, i) => (
            <div
              key={t.tag}
              className="grid grid-cols-1 lg:grid-cols-[minmax(0,5fr)_minmax(0,7fr)] gap-10 lg:gap-16 py-16 border-b border-warm-line last:border-b-0 items-center"
            >
              <FadeIn className={i % 2 === 1 ? 'lg:order-2' : ''}>
                <p className="label-small mb-5 text-accent">{t.tag}</p>
                <h3 className="heading-display text-[clamp(1.8rem,3vw,2.5rem)] text-ink mb-5">{t.title}</h3>
                <p className="text-warm-muted text-[15px] leading-relaxed font-light mb-7">{t.desc}</p>
                <ul className="space-y-3">
                  {t.points.map((p) => (
                    <li key={p} className="flex gap-3 text-[13px] text-ink leading-relaxed">
                      <span className="text-accent shrink-0">—</span>
                      {p}
                    </li>
                  ))}
                </ul>
              </FadeIn>
              <FadeIn delay={80} className={i % 2 === 1 ? 'lg:order-1' : ''}>
                <Screenshot src={t.img.src} alt={t.img.alt} width={t.img.w} height={t.img.h} url={t.url} />
              </FadeIn>
            </div>
          ))}
        </div>
      </section>

      {/* Compare */}
      <section id="compare" className="border-b border-warm-line bg-warm-section scroll-mt-14">
        <div className="max-w-7xl mx-auto px-8 py-20">
          <div className="flex items-baseline gap-6 mb-12">
            <span className="label-small">03</span>
            <h2 className="heading-display text-[clamp(2.4rem,5vw,4rem)] text-ink">
              The SSH ritual, retired
            </h2>
          </div>

          <div className="border border-warm-line bg-cream overflow-x-auto">
            <table className="w-full min-w-[640px] text-left">
              <thead>
                <tr className="border-b border-warm-line">
                  <th className="label-small font-normal px-6 py-4 w-[26%]">Task</th>
                  <th className="label-small font-normal px-6 py-4">By hand over SSH</th>
                  <th className="label-small font-normal px-6 py-4 text-accent">With deployhelper</th>
                </tr>
              </thead>
              <tbody>
                {compare.map(([task, manual, dh]) => (
                  <tr key={task} className="border-b border-warm-line last:border-b-0">
                    <td className="px-6 py-4 text-[13px] text-ink font-medium">{task}</td>
                    <td className="px-6 py-4 text-[13px] text-warm-muted font-light">{manual}</td>
                    <td className="px-6 py-4 text-[13px] text-ink">{dh}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      </section>

      {/* How it works */}
      <section id="how-it-works" className="border-b border-warm-line scroll-mt-14">
        <div className="max-w-7xl mx-auto px-8 py-20">
          <div className="flex items-baseline gap-6 mb-16">
            <span className="label-small">04</span>
            <h2 className="heading-display text-[clamp(2.4rem,5vw,4rem)] text-ink">
              How it works
            </h2>
          </div>

          <div className="grid grid-cols-1 md:grid-cols-3 border-y border-warm-line">
            {steps.map((step, i) => (
              <FadeIn key={step.number} delay={i * 80}>
                <div className={`p-8 h-full ${i < 2 ? 'border-b md:border-b-0 md:border-r border-warm-line' : ''}`}>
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
            <div id="install" className="mt-12 scroll-mt-24 max-w-3xl">
              <p className="label-small mb-4">Install</p>
              <CopyCommand command={INSTALL_CMD} />
              <p className="text-warm-muted text-[13px] font-light mt-3 leading-relaxed">
                Run it on a fresh Ubuntu, Debian, Fedora, Rocky, Alma or Arch server, as root. Then open the
                console with the SSH command it prints. Add <code>--tools=none</code> to skip the extras, or{' '}
                <code>--uninstall</code> to remove it again (your apps and data are kept).{' '}
                <a href="/install.sh" className="text-ink underline underline-offset-2 hover:text-accent">
                  Read install.sh
                </a>{' '}
                before you run it.
              </p>
            </div>
          </FadeIn>
        </div>
      </section>

      {/* FAQ */}
      <section id="faq" className="border-b border-warm-line scroll-mt-14">
        <div className="max-w-7xl mx-auto px-8 py-20 grid grid-cols-1 lg:grid-cols-[1fr_2fr] gap-12">
          <div className="flex items-baseline gap-6">
            <span className="label-small">05</span>
            <h2 className="heading-display text-[clamp(2.4rem,5vw,4rem)] text-ink">Questions</h2>
          </div>
          <div className="border-t border-warm-line">
            {faqs.map((f) => (
              <details key={f.q} className="group border-b border-warm-line">
                <summary className="flex items-center justify-between gap-6 py-6 cursor-pointer list-none text-ink text-[15px] font-medium hover:text-accent transition-colors [&::-webkit-details-marker]:hidden">
                  {f.q}
                  <span className="text-warm-subtle text-xl leading-none transition-transform duration-150 group-open:rotate-45">+</span>
                </summary>
                <p className="text-warm-muted text-[14px] leading-relaxed font-light pb-6 pr-10">{f.a}</p>
              </details>
            ))}
          </div>
        </div>
      </section>

      {/* CTA */}
      <FadeIn>
        <section className="max-w-7xl mx-auto px-8 py-24">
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
              <a href="#tour" className="btn-ghost">
                Take the tour
              </a>
            </div>
          </div>
        </section>
      </FadeIn>
    </>
  )
}
