'use client'

import { useState } from 'react'
import { AuthCard } from '@/components/AuthCard'
import { DASHBOARD_URL, postAuth } from '@/lib/auth'

export function LoginForm() {
  const [form, setForm] = useState({ email: '', password: '' })
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(false)

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    setLoading(true)
    setError('')
    try {
      await postAuth('login', form)
      window.location.assign(DASHBOARD_URL)
    } catch (err) {
      setError((err as Error).message)
      setLoading(false)
    }
  }

  return (
    <AuthCard
      title="Welcome back"
      sub="Sign in to your deploy dashboard"
      footerText="Don't have an account?"
      footerLink={{ href: '/register', label: 'Create one' }}
    >
      <form onSubmit={submit}>
        <div className="mb-3.5">
          <label htmlFor="email" className="field-label">Email address</label>
          <input
            id="email"
            type="email"
            className="field-input"
            value={form.email}
            onChange={(e) => setForm((f) => ({ ...f, email: e.target.value }))}
            placeholder="you@example.com"
            autoComplete="email"
            required
          />
        </div>
        <div className="mb-3.5">
          <label htmlFor="password" className="field-label">Password</label>
          <input
            id="password"
            type="password"
            className="field-input"
            value={form.password}
            onChange={(e) => setForm((f) => ({ ...f, password: e.target.value }))}
            placeholder="••••••••"
            autoComplete="current-password"
            required
          />
        </div>

        {error && <p className="form-error mb-4" role="alert">{error}</p>}

        <button type="submit" className="btn-primary w-full justify-center" disabled={loading}>
          {loading ? <span className="spinner" /> : 'Sign in'}
        </button>
      </form>
    </AuthCard>
  )
}
