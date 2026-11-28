import { Component, type ReactNode } from 'react'

// Catches a crash while drawing a page and shows what happened, instead of
// leaving a blank screen.
export default class ErrorBoundary extends Component<{ children: ReactNode }, { error: Error | null }> {
  state = { error: null as Error | null }

  static getDerivedStateFromError(error: Error) {
    return { error }
  }

  render() {
    if (!this.state.error) return this.props.children
    return (
      <div className="panel">
        <h3>This page ran into a problem</h3>
        <p className="error" style={{ fontFamily: 'var(--font-mono)' }}>{this.state.error.message}</p>
        <p className="muted">The rest of the console is fine. You can reload, or go back to another page.</p>
        <button onClick={() => window.location.reload()}>Reload</button>
      </div>
    )
  }
}
