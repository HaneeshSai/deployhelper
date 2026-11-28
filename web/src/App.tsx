import { lazy, Suspense, useEffect, useState } from 'react'
import { NavLink, Route, Routes, useLocation } from 'react-router-dom'
import { api, LOGIN_URL } from './api'
import { Logo } from './components/Logo'
import ErrorBoundary from './components/ErrorBoundary'
import Dashboard from './pages/Dashboard'
import Apps from './pages/Apps'
import NewApp from './pages/NewApp'
import AppDetail from './pages/AppDetail'
import Logs from './pages/Logs'
import Metrics from './pages/Metrics'
import Firewall from './pages/Firewall'
import Databases from './pages/Databases'
import DatabaseView from './pages/DatabaseView'

const TerminalPage = lazy(() => import('./pages/Terminal'))

export default function App() {
  // Without a login there is nothing to sign out of.
  const [hasLogin, setHasLogin] = useState(false)
  const location = useLocation()
  useEffect(() => {
    api.systemInfo().then((i) => setHasLogin(i.auth)).catch(() => {})
  }, [])

  return (
    <div className="layout">
      <aside className="sidebar">
        <div className="sidebar-logo">
          <Logo />
        </div>
        <nav>
          <div className="sidebar-section">Manage</div>
          <NavLink to="/" end>
            <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
              <rect x="2" y="2.5" width="12" height="4.5" rx="1" />
              <rect x="2" y="9" width="12" height="4.5" rx="1" />
              <path d="M4.5 4.75h.01M4.5 11.25h.01" />
            </svg>
            <span>System</span>
          </NavLink>
          <NavLink to="/apps">
            <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
              <rect x="2" y="2" width="5" height="5" rx="1" />
              <rect x="9" y="2" width="5" height="5" rx="1" />
              <rect x="2" y="9" width="5" height="5" rx="1" />
              <rect x="9" y="9" width="5" height="5" rx="1" />
            </svg>
            <span>Apps</span>
          </NavLink>
          <NavLink to="/metrics">
            <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
              <path d="M2 13V3M2 13h12M5 10l3-3 2 2 4-5" />
            </svg>
            <span>Metrics</span>
          </NavLink>
          <NavLink to="/firewall">
            <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
              <path d="M8 2l5 2v4c0 3-2.2 5-5 6-2.8-1-5-3-5-6V4l5-2z" />
            </svg>
            <span>Ports</span>
          </NavLink>
          <NavLink to="/databases">
            <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
              <ellipse cx="8" cy="4" rx="5" ry="2" />
              <path d="M3 4v8c0 1.1 2.2 2 5 2s5-.9 5-2V4M3 8c0 1.1 2.2 2 5 2s5-.9 5-2" />
            </svg>
            <span>Databases</span>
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
            <button
              className="ghost"
              onClick={() => api.logout().catch(() => {}).finally(() => window.location.assign(LOGIN_URL))}
            >
              Sign out
            </button>
          </div>
        )}
      </aside>
      <main className="content">
        <div className="page">
          {/* Keyed by path so moving to another page clears a crashed one. */}
          <ErrorBoundary key={location.pathname}>
          <Routes>
            <Route path="/" element={<Dashboard />} />
            <Route path="/apps" element={<Apps />} />
            <Route path="/apps/new" element={<NewApp />} />
            <Route path="/apps/:id" element={<AppDetail />} />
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
