import { lazy, Suspense, useEffect, useState } from 'react'
import { Link, NavLink, Route, Routes, useLocation } from 'react-router-dom'
import { api, auth, setAuthMode, LOGIN_URL, type AuthStatus } from './api'
import { Logo } from './components/Logo'
import ErrorBoundary from './components/ErrorBoundary'
import Dashboard from './pages/Dashboard'
import Apps from './pages/Apps'
import NewApp from './pages/NewApp'
import AppDetail from './pages/AppDetail'
import Projects from './pages/Projects'
import NewProject from './pages/NewProject'
import ProjectDetail from './pages/ProjectDetail'
import Logs from './pages/Logs'
import Metrics from './pages/Metrics'
import Firewall from './pages/Firewall'
import Databases from './pages/Databases'
import DatabaseView from './pages/DatabaseView'
import Services from './pages/Services'
import Caddy from './pages/Caddy'
import AutoDeploy from './pages/AutoDeploy'
import SignIn from './pages/SignIn'
import InsecureBanner from './components/InsecureBanner'
import ChangePassword from './components/ChangePassword'

const TerminalPage = lazy(() => import('./pages/Terminal'))

export default function App() {
  // Without a login there is nothing to sign out of.
  const [status, setStatus] = useState<AuthStatus | null>(null)
  const [statusError, setStatusError] = useState('')
  const [changing, setChanging] = useState(false)
  const location = useLocation()

  const refreshStatus = () =>
    auth
      .status()
      .then((st) => {
        setAuthMode(st.mode)
        setStatus(st)
      })
      .catch((e: Error) => setStatusError(e.message))

  useEffect(() => {
    refreshStatus()
    // The owner login expires or is reset: show the sign-in screen again.
    const back = () => setStatus((st) => (st && st.mode === 'owner' ? { ...st, signedIn: false, configured: true } : st))
    window.addEventListener('dh:unauthorized', back)
    return () => window.removeEventListener('dh:unauthorized', back)
  }, [])

  if (statusError) return <div className="signin"><p className="error">{statusError}</p></div>
  if (!status) return <div className="signin"><p className="muted">loading…</p></div>
  if (status.mode === 'owner' && !status.signedIn) {
    return <SignIn status={status} onDone={() => refreshStatus()} />
  }
  const hasLogin = status.mode !== 'none'
  const onProjects = location.pathname === '/' || (location.pathname.startsWith('/projects/') && location.pathname !== '/projects/new')

  return (
    <div className="layout">
      <aside className="sidebar">
        <div className="sidebar-logo">
          <Logo />
        </div>
        <div className="sidebar-new">
          <Link to="/projects/new">
            <button>
              <svg width="15" height="15" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round">
                <path d="M8 3v10M3 8h10" />
              </svg>
              <span>New project</span>
            </button>
          </Link>
        </div>
        <nav>
          <div className="sidebar-section">Deploy</div>
          <NavLink to="/" end className={() => (onProjects ? 'active' : '')}>
            <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
              <rect x="2" y="2" width="5" height="5" rx="1.2" />
              <rect x="9" y="2" width="5" height="5" rx="1.2" />
              <rect x="2" y="9" width="5" height="5" rx="1.2" />
              <rect x="9" y="9" width="5" height="5" rx="1.2" />
            </svg>
            <span>Projects</span>
          </NavLink>
          <NavLink to="/apps">
            <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
              <circle cx="8" cy="8" r="6" />
              <path d="M2 8h12M8 2c2 1.8 3 3.8 3 6s-1 4.2-3 6c-2-1.8-3-3.8-3-6s1-4.2 3-6z" />
            </svg>
            <span>Sites on this server</span>
          </NavLink>
          <NavLink to="/auto-deploy">
            <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
              <path d="M13 8a5 5 0 1 1-1.5-3.5M13 2.5V5h-2.5" />
            </svg>
            <span>Auto-deploy</span>
          </NavLink>

          <div className="sidebar-section">Server</div>
          <NavLink to="/system">
            <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
              <rect x="2" y="2.5" width="12" height="4.5" rx="1" />
              <rect x="2" y="9" width="12" height="4.5" rx="1" />
              <path d="M4.5 4.75h.01M4.5 11.25h.01" />
            </svg>
            <span>Overview &amp; tools</span>
          </NavLink>
          <NavLink to="/metrics">
            <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
              <path d="M2 13V3M2 13h12M5 10l3-3 2 2 4-5" />
            </svg>
            <span>Metrics</span>
          </NavLink>
          <NavLink to="/databases">
            <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
              <ellipse cx="8" cy="4" rx="5" ry="2" />
              <path d="M3 4v8c0 1.1 2.2 2 5 2s5-.9 5-2V4M3 8c0 1.1 2.2 2 5 2s5-.9 5-2" />
            </svg>
            <span>Databases</span>
          </NavLink>
          <NavLink to="/services">
            <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
              <circle cx="8" cy="8" r="2.2" />
              <path d="M8 2v1.6M8 12.4V14M2 8h1.6M12.4 8H14M3.8 3.8l1.1 1.1M11.1 11.1l1.1 1.1M3.8 12.2l1.1-1.1M11.1 4.9l1.1-1.1" />
            </svg>
            <span>Services</span>
          </NavLink>
          <NavLink to="/caddy">
            <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
              <path d="M3 3.5h10v9H3z" />
              <path d="M5.5 6.5l2 1.5-2 1.5M8.5 10h2" />
            </svg>
            <span>Caddy (web server)</span>
          </NavLink>
          <NavLink to="/firewall">
            <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
              <path d="M8 2l5 2v4c0 3-2.2 5-5 6-2.8-1-5-3-5-6V4l5-2z" />
            </svg>
            <span>Ports &amp; firewall</span>
          </NavLink>
          <NavLink to="/logs">
            <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
              <path d="M3 3.5h10M3 6.5h10M3 9.5h6M3 12.5h8" />
            </svg>
            <span>Logs</span>
          </NavLink>
          <NavLink to="/terminal">
            <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
              <path d="M3 4.5l4 3.5-4 3.5M8.5 12H13" />
            </svg>
            <span>Terminal</span>
          </NavLink>
        </nav>
        {hasLogin && (
          <div className="sidebar-footer">
            {status.mode === 'owner' && (
              <button className="ghost" onClick={() => setChanging(true)}>
                Change password
              </button>
            )}
            <button
              className="ghost"
              onClick={() =>
                api
                  .logout()
                  .catch(() => {})
                  .finally(() => (status.mode === 'owner' ? refreshStatus() : window.location.assign(LOGIN_URL)))
              }
            >
              Sign out
            </button>
          </div>
        )}
        {changing && <ChangePassword onClose={() => setChanging(false)} />}
      </aside>
      <main className="content">
        <div className="page">
          <InsecureBanner />
          {/* Keyed by path so moving to another page clears a crashed one. */}
          <ErrorBoundary key={location.pathname}>
          <Routes>
            <Route path="/" element={<Projects />} />
            <Route path="/projects/new" element={<NewProject />} />
            <Route path="/projects/:id" element={<ProjectDetail />} />
            <Route path="/system" element={<Dashboard />} />
            <Route path="/apps" element={<Apps />} />
            <Route path="/apps/new" element={<NewApp />} />
            <Route path="/auto-deploy" element={<AutoDeploy />} />
            <Route path="/apps/:id" element={<AppDetail />} />
            <Route path="/services" element={<Services />} />
            <Route path="/caddy" element={<Caddy />} />
            <Route path="/logs" element={<Logs />} />
            <Route path="/metrics" element={<Metrics />} />
            <Route path="/firewall" element={<Firewall />} />
            <Route path="/databases" element={<Databases />} />
            <Route path="/databases/:db" element={<DatabaseView />} />
            <Route
              path="/terminal"
              element={
                <Suspense fallback={<p className="muted">loading terminal…</p>}>
                  <TerminalPage />
                </Suspense>
              }
            />
          </Routes>
          </ErrorBoundary>
        </div>
      </main>
    </div>
  )
}
