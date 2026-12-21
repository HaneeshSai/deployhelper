import type { CSSProperties, ReactNode } from 'react'
import { CopyCommand } from '@/components/CopyCommand'
import { DeployDemo } from '@/components/DeployDemo'
import { Reveal } from '@/components/Reveal'
import { Screenshot } from '@/components/Screenshot'
import { Tour } from '@/components/Tour'
import { GITHUB_URL, INSTALL_CMD } from '@/lib/links'

const STICKERS = [
  { label: 'No Docker', color: 'bg-tangerine', className: '-top-5 left-[7%]', r: -6 },
  { label: 'Free HTTPS', color: 'bg-mint', className: '-top-4 right-[9%]', r: 5 },
  { label: 'PostgreSQL', color: 'bg-sky', className: '-bottom-5 left-[12%]', r: -4 },
  { label: '1 GB is enough', color: 'bg-pink', className: 'top-[30%] -right-9', r: 7 },
]

const STACK = ['Node.js', 'React', 'Next.js', 'Go', 'Python', 'Java', 'Rust', 'Bun', 'PostgreSQL', 'Caddy', 'systemd']

const COMPARE = [
  ['Deploy a change', 'ssh, git pull, build, restart, pray', 'git push'],
  ['Add a domain', 'Edit the Caddyfile and hope it reloads', 'Type it in, save'],
  ['Create a database', 'CREATE ROLE, CREATE DATABASE, GRANT…', 'One name, one click'],
  ['Keep an app running', 'Write a systemd unit by hand', 'Written for you'],
  ['Find what broke', 'journalctl, grep, scroll, repeat', 'It’s on the app’s page'],
]

const STEPS = [
  {
    title: 'Run one command',
    body: 'On Ubuntu, Debian, Fedora, Rocky, Alma or Arch. It checks what’s already installed and leaves that alone.',
    color: 'bg-lilac',
  },
  {
    title: 'Open the console',
    body: 'Give it a domain, or use the SSH command the installer prints. One password guards it.',
    color: 'bg-butter',
  },
  {
    title: 'Paste your repo',
    body: 'Check what it found, add your domains and deploy. Add the webhook, and every push after that is live.',
    color: 'bg-mint',
  },
]

const FAQS = [
  {
    q: 'What does the server need?',
    a: 'Ubuntu, Debian, Fedora, Rocky, Alma or Arch on amd64 or arm64, and root access. About 1 GB of RAM is fine. Servers under 2 GB with no swap get a 2 GB swap file on a fresh install, unless you pass --no-swap.',
  },
  {
    q: 'Is the console open to the internet?',
    a: 'Not by default. It listens on 127.0.0.1 and you reach it through an SSH tunnel. If you give it a domain, it’s served over HTTPS behind your owner password. The console includes a root terminal, so choose a long one.',
  },
  {
    q: 'Why no Docker?',
    a: 'On a small server, Docker’s memory and disk use hurts. deployhelper runs your apps as plain systemd services, so you can inspect or change everything it sets up by hand.',
  },
  {
    q: 'Will it break the sites I already have?',
    a: 'It’s built not to. When it publishes an app, it only edits its own marked section of your Caddyfile. Every change is checked first and backed up, and the old file is put back if Caddy refuses to reload.',
  },
  {
    q: 'Can I deploy a private repo?',
    a: 'Yes. It first tries the git access your server already has. If that doesn’t work, it can make a read-only deploy key for that one repo, or you can use an access token.',
  },
  {
    q: 'How do I update or remove it?',
    a: 'Run the install command again to update. Your apps, variables and databases are left alone. Add --uninstall to remove it; your apps and data stay on the server.',
  },
]

const delay = (ms: number) => ({ '--reveal-delay': `${ms}ms` }) as CSSProperties

function Heading({ children, intro, dark }: { children: ReactNode; intro?: ReactNode; dark?: boolean }) {
  return (
    <div className="max-w-3xl" data-reveal>
      <h2 className={`text-[clamp(2rem,4.6vw,3.75rem)] ${dark ? 'text-cream' : ''}`}>{children}</h2>
      {intro && (
        <p className={`mt-5 max-w-[56ch] text-lg leading-relaxed ${dark ? 'text-cream/75' : 'text-muted'}`}>{intro}</p>
      )}
    </div>
  )
}

function Hero() {
  return (
    <section id="top" className="relative overflow-hidden pt-32 pb-16 md:pt-40 md:pb-20">
      <div className="dots pointer-events-none absolute inset-0 [mask-image:radial-gradient(ellipse_at_top,black_10%,transparent_65%)]" />
      <div className="container-x relative">
        <h1 className="text-[clamp(2.7rem,8.4vw,7.75rem)] leading-[0.96]">
          Push your code.
          <br />
          <span className="marker">It&rsquo;s live.</span>
        </h1>
        <div className="mt-9 grid gap-8 lg:grid-cols-[1fr_1.55fr] lg:items-end lg:gap-10">
          <p className="max-w-[44ch] text-lg leading-relaxed text-ink-2 md:text-xl">
            deployhelper turns a cheap VPS into your own deploy platform. Frontends, backends, domains and databases, all
            from one dashboard. Free and open source.
          </p>
          <div className="min-w-0">
            <CopyCommand command={INSTALL_CMD} />
          </div>
        </div>

        <div className="relative mt-16 md:mt-20">
          <DeployDemo />
          {STICKERS.map((s) => (
            <span
              key={s.label}
              aria-hidden="true"
              className={`absolute hidden h-11 animate-float items-center rounded-full px-5 font-semibold shadow-[0_12px_24px_-12px_rgba(17,17,16,0.45)] xl:inline-flex ${s.color} ${s.className}`}
              style={{ '--r': `${s.r}deg`, animationDelay: `${s.r * 0.3}s` } as CSSProperties}
            >
              {s.label}
            </span>
          ))}
        </div>
      </div>
    </section>
  )
}

function Stack() {
  return (
    <div className="overflow-hidden py-6">
      <div className="-mx-4 -rotate-1 bg-lime py-4">
        <p className="sr-only">Works with {STACK.join(', ')}</p>
        <div aria-hidden="true" className="flex w-max animate-marquee">
          {[...STACK, ...STACK, ...STACK, ...STACK].map((t, i) => (
            <span key={i} className="flex items-center font-display text-xl font-semibold tracking-[-0.04em] whitespace-nowrap">
              <span className="px-6">{t}</span>
              <span className="h-2.5 w-2.5 rounded-full bg-ink" />
            </span>
          ))}
        </div>
      </div>
    </div>
  )
}

function Projects() {
  return (
    <section id="projects" className="container-x py-16 md:py-24">
      <Heading intro="Paste a repo. deployhelper finds the apps inside, works out how to build each one, and deploys them together.">
        Frontend and backend. One button.
      </Heading>

      <div className="mt-12 grid gap-4 lg:grid-cols-12">
        <div className="overflow-hidden rounded-[2rem] bg-lilac p-6 pb-0 sm:p-10 sm:pb-0 lg:col-span-12" data-reveal>
          <div className="grid gap-8 lg:grid-cols-[1fr_1.9fr] lg:gap-12">
            <div className="lg:pb-10">
              <h3 className="font-display text-[clamp(1.6rem,2.6vw,2.25rem)] leading-[1.08] font-semibold tracking-[-0.035em]">
                It reads your repo, so you don&rsquo;t fill in forms.
              </h3>
              <p className="mt-4 text-lg leading-relaxed text-ink/80">
                Build commands, start commands and variables are suggested for you. Set the API&rsquo;s domain and your
                frontend&rsquo;s API address fills itself in.
              </p>
              <p className="mt-4 text-lg leading-relaxed text-ink/80">
                Works with npm, yarn and pnpm workspaces, separate folders, plain HTML, Go and Python.
              </p>
            </div>
            <Screenshot
              name="new-project"
              alt="The new project screen, with a storefront and an API found in one repository"
              path="/projects/new"
              className="rounded-b-none lg:max-h-[30rem]"
            />
          </div>
        </div>

        <div className="flex flex-col rounded-[2rem] bg-butter p-6 sm:p-8 lg:col-span-5" data-reveal>
          <h3 className="font-display text-2xl leading-tight font-semibold tracking-[-0.035em]">One webhook for the whole repo</h3>
          <p className="mt-3 leading-relaxed text-ink/80">
            Push to your branch and every part is updated. Webhooks are signature-checked, so a stranger can’t trigger one.
          </p>
          <div className="mt-8 flex flex-1 flex-col justify-end gap-2 font-mono text-[13px]">
            {['pull once', 'install once', 'build each part', 'restart and check'].map((t, i) => (
              <span key={t} className="flex items-center gap-3 rounded-full bg-cream px-4 py-2.5" style={{ marginLeft: `${i * 7}%` }}>
                <span className="h-2 w-2 shrink-0 rounded-full bg-green" />
                {t}
              </span>
            ))}
          </div>
        </div>

        <div className="flex flex-col overflow-hidden rounded-[2rem] bg-sky p-6 pb-0 sm:p-8 sm:pb-0 lg:col-span-7" data-reveal style={delay(80)}>
          <h3 className="font-display text-2xl leading-tight font-semibold tracking-[-0.035em]">All your projects in one place</h3>
          <p className="mt-3 max-w-[48ch] leading-relaxed text-ink/80">See what&rsquo;s live, what failed and where each part is running.</p>
          <Screenshot
            name="projects"
            alt="The projects page with three live projects"
            className="mt-8 max-h-[21rem] rounded-b-none"
          />
        </div>
      </div>
    </section>
  )
}

function TourSection() {
  return (
    <section id="tour" className="container-x py-16 md:py-24">
      <Heading intro="Real screens from the console, showing a sample shop.">Everything else your server needs.</Heading>
      <div className="mt-12" data-reveal>
        <Tour />
      </div>
    </section>
  )
}

function Existing() {
  return (
    <section className="container-x py-8 md:py-12">
      <div className="dots-light overflow-hidden rounded-[2.25rem] bg-night px-5 pt-14 sm:px-10 md:rounded-[2.75rem] md:pt-20 lg:px-14">
        <Heading
          dark
          intro="deployhelper reads your Caddyfile and services, then shows which repo is behind each site. Pick the ones you want on auto-deploy. The rest carry on as they are."
        >
          Already have a server running? Bring it.
        </Heading>
        <div className="mt-12" data-reveal>
          <Screenshot
            name="sites"
            alt="Sites found on a server, each with its repository, build folder and service"
            path="/apps"
            className="max-h-[36rem] rounded-b-none"
          />
        </div>
      </div>
    </section>
  )
}

function Compare() {
  return (
    <section id="compare" className="container-x py-16 md:py-24">
      <Heading>You, on a Friday night. Before and after.</Heading>
      <div className="mt-12 overflow-hidden rounded-[2rem] bg-card ring-1 ring-ink/[0.06]" data-reveal>
        <table className="w-full text-left">
          <thead className="hidden md:table-header-group">
            <tr className="text-[0.9375rem] font-semibold">
              <th scope="col" className="w-[26%] px-8 py-5">You want to</th>
              <th scope="col" className="px-8 py-5">By hand</th>
              <th scope="col" className="bg-lime px-8 py-5">With deployhelper</th>
            </tr>
          </thead>
          <tbody>
            {COMPARE.map(([task, before, after]) => (
              <tr key={task} className="block border-t border-ink/[0.08] first:border-t-0 md:table-row md:first:border-t">
                <th scope="row" className="block px-6 pt-6 text-xl font-bold tracking-tight md:table-cell md:px-8 md:py-6">{task}</th>
                <td className="block px-6 pt-2 pb-3 text-muted md:table-cell md:px-8 md:py-6">
                  <span className="sr-only md:hidden">By hand: </span>
                  <s className="decoration-tangerine decoration-[1.5px]">{before}</s>
                </td>
                <td className="block bg-lime px-6 py-3 text-lg font-semibold md:table-cell md:px-8 md:py-6">{after}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </section>
  )
}

function Install() {
  return (
    <section id="install" className="container-x py-16 md:py-24">
      <Heading>From blank server to live site.</Heading>
      <ol className="mt-12 grid gap-4 md:grid-cols-3">
        {STEPS.map((s, i) => (
          <li key={s.title} className="rounded-[1.75rem] bg-card p-6 ring-1 ring-ink/[0.06] sm:p-8" data-reveal style={delay(i * 90)}>
            <span className={`flex h-14 w-14 items-center justify-center rounded-full font-display text-xl font-semibold ${s.color}`}>
              {i + 1}
            </span>
            <h3 className="mt-6 text-2xl font-bold tracking-tight">{s.title}</h3>
            <p className="mt-2 leading-relaxed text-muted">{s.body}</p>
          </li>
        ))}
      </ol>
      <div className="mt-6" data-reveal>
        <CopyCommand command={INSTALL_CMD} />
        <p className="mt-4 px-2 text-muted">
          It runs as root, so{' '}
          <a href="/install.sh" className="font-semibold text-ink underline underline-offset-4">
            read install.sh
          </a>{' '}
          first if you like. The{' '}
          <a href={GITHUB_URL} className="font-semibold text-ink underline underline-offset-4">
            full source is on GitHub
          </a>
          .
        </p>
      </div>
    </section>
  )
}

function Faq() {
  return (
    <section id="faq" className="container-x grid gap-10 py-16 md:py-24 lg:grid-cols-[1fr_1.7fr] lg:gap-16">
      <Heading>Fair questions.</Heading>
      <div className="space-y-3">
        {FAQS.map((f) => (
          <details key={f.q} className="group rounded-[1.5rem] bg-card ring-1 ring-ink/[0.06] open:bg-butter">
            <summary className="flex cursor-pointer list-none items-center justify-between gap-6 px-6 py-5 text-lg font-bold tracking-tight [&::-webkit-details-marker]:hidden">
              {f.q}
              <span aria-hidden="true" className="flex h-9 w-9 shrink-0 items-center justify-center rounded-full bg-ink text-xl leading-none text-cream transition-transform duration-300 ease-spring group-open:rotate-45">
                +
              </span>
            </summary>
            <p className="max-w-[62ch] px-6 pb-6 leading-relaxed text-ink-2">{f.a}</p>
          </details>
        ))}
      </div>
    </section>
  )
}

function Closing() {
  return (
    <section className="container-x pt-8 pb-14">
      <div className="rounded-[2.25rem] bg-indigo px-6 py-16 text-center text-white sm:rounded-[2.75rem] md:py-24" data-reveal>
        <h2 className="mx-auto max-w-[14ch] text-[clamp(2.3rem,6.4vw,5.5rem)]">Stop SSH-ing in to deploy.</h2>
        <div className="mt-10 flex flex-wrap items-start justify-center gap-4">
          <a href="#install" className="keycap">
            <span className="keycap-top">Install it</span>
          </a>
          <a href={GITHUB_URL} className="keycap keycap-card">
            <span className="keycap-top">See the code</span>
          </a>
        </div>
      </div>
    </section>
  )
}

export default function HomePage() {
  return (
    <>
      <Hero />
      <Stack />
      <Projects />
      <TourSection />
      <Existing />
      <Compare />
      <Install />
      <Faq />
      <Closing />
      <Reveal />
    </>
  )
}
