'use client'

import { useState } from 'react'
import { AuthCard } from '@/components/AuthCard'
import { DASHBOARD_URL, postAuth } from '@/lib/auth'
import { companySizes, referralSources, useCases } from '@/lib/options'

type AccountType = 'personal' | 'company'

const initial = {
  firstName: '',
  lastName: '',
  email: '',
  phone: '',
  country: '',
  accountType: 'personal' as AccountType,
  companyName: '',
  jobTitle: '',
  companySize: '',
  companyWebsite: '',
  useCase: '',
  referralSource: '',
  password: '',
  confirmPassword: '',
  marketingOptIn: false,
}

type FormState = typeof initial
type ChangeEvent = React.ChangeEvent<HTMLInputElement | HTMLSelectElement>

function Section({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <fieldset className="border-t border-warm-line pt-5 first:border-t-0 first:pt-0">
      <legend className="label-small mb-4 p-0 float-left w-full">{title}</legend>
      <div className="clear-both space-y-3.5">{children}</div>
    </fieldset>
  )
}

function Field({
  label,
  htmlFor,
  hint,
  optional,
  children,
}: {
  label: string
  htmlFor: string
  hint?: string
  optional?: boolean
  children: React.ReactNode
}) {
  return (
    <div>
      <label htmlFor={htmlFor} className="field-label">
        {label}
        {optional && <span className="text-warm-subtle normal-case tracking-normal font-normal"> · optional</span>}
      </label>
      {children}
      {hint && <p className="text-[11px] text-warm-subtle mt-1">{hint}</p>}
    </div>
  )
}

export function RegisterForm() {
  const [form, setForm] = useState<FormState>(initial)
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(false)

  const set =
    (key: keyof FormState) =>
    (e: ChangeEvent) =>
      setForm((f) => ({ ...f, [key]: e.target.value }))

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    setError('')
    if (form.password !== form.confirmPassword) {
      setError("Passwords don't match.")
      return
    }

    const { confirmPassword: _confirm, ...rest } = form
    const body =
      form.accountType === 'company'
        ? rest
        : { ...rest, companyName: '', jobTitle: '', companySize: '', companyWebsite: '' }

    setLoading(true)
    try {
      await postAuth('register', body)
      window.location.assign(DASHBOARD_URL)
    } catch (err) {
      setError((err as Error).message)
      setLoading(false)
    }
  }

  const company = form.accountType === 'company'

  return (
    <AuthCard
      wide
      title="Create your account"
      sub="Tell us a little about you and what you're building"
      footerText="Already have an account?"
      footerLink={{ href: '/login', label: 'Sign in' }}
    >
      <form onSubmit={submit} className="space-y-6">
        <Section title="About you">
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
            <Field label="First name" htmlFor="firstName">
              <input id="firstName" className="field-input" value={form.firstName} onChange={set('firstName')} autoComplete="given-name" maxLength={60} required />
            </Field>
            <Field label="Last name" htmlFor="lastName">
              <input id="lastName" className="field-input" value={form.lastName} onChange={set('lastName')} autoComplete="family-name" maxLength={60} required />
            </Field>
          </div>
          <Field label="Email address" htmlFor="email">
            <input id="email" type="email" className="field-input" value={form.email} onChange={set('email')} placeholder="you@example.com" autoComplete="email" required />
          </Field>
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
            <Field label="Phone" htmlFor="phone" optional hint="Include the country code">
              <input id="phone" type="tel" className="field-input" value={form.phone} onChange={set('phone')} placeholder="+91 98765 43210" autoComplete="tel" />
            </Field>
            <Field label="Country" htmlFor="country" optional>
              <input id="country" className="field-input" value={form.country} onChange={set('country')} placeholder="India" autoComplete="country-name" maxLength={80} />
            </Field>
          </div>
        </Section>

        <Section title="What are you building?">
          <div>
            <span className="field-label">Signing up as</span>
            <div className="grid grid-cols-2 gap-2">
              {(['personal', 'company'] as const).map((type) => (
                <label key={type} className="cursor-pointer">
                  <input
                    type="radio"
                    name="accountType"
                    value={type}
                    checked={form.accountType === type}
                    onChange={() => setForm((f) => ({ ...f, accountType: type }))}
                    className="peer sr-only"
                  />
                  <span className="block text-center text-[13px] py-2 border border-warm-line rounded-[3px] bg-white text-warm-muted transition-colors peer-checked:border-ink peer-checked:text-ink peer-checked:font-medium peer-focus-visible:border-accent">
                    {type === 'personal' ? 'Individual' : 'Company'}
                  </span>
                </label>
              ))}
            </div>
          </div>

          {company && (
            <>
              <Field label="Company name" htmlFor="companyName">
                <input id="companyName" className="field-input" value={form.companyName} onChange={set('companyName')} autoComplete="organization" maxLength={100} required />
              </Field>
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
                <Field label="Your role" htmlFor="jobTitle" optional>
                  <input id="jobTitle" className="field-input" value={form.jobTitle} onChange={set('jobTitle')} placeholder="CTO" autoComplete="organization-title" maxLength={80} />
                </Field>
                <Field label="Company size" htmlFor="companySize" optional>
                  <select id="companySize" className="field-input" value={form.companySize} onChange={set('companySize')}>
                    <option value="">Select…</option>
                    {companySizes.map((o) => (
                      <option key={o.value} value={o.value}>{o.label}</option>
                    ))}
                  </select>
                </Field>
              </div>
              <Field label="Company website" htmlFor="companyWebsite" optional>
                <input id="companyWebsite" className="field-input" value={form.companyWebsite} onChange={set('companyWebsite')} placeholder="acme.com" autoComplete="url" maxLength={200} />
              </Field>
            </>
          )}

          <Field label="What will you deploy?" htmlFor="useCase" optional>
            <select id="useCase" className="field-input" value={form.useCase} onChange={set('useCase')}>
              <option value="">Select…</option>
              {useCases.map((o) => (
                <option key={o.value} value={o.value}>{o.label}</option>
              ))}
            </select>
          </Field>
          <Field label="How did you hear about us?" htmlFor="referralSource" optional>
            <select id="referralSource" className="field-input" value={form.referralSource} onChange={set('referralSource')}>
              <option value="">Select…</option>
              {referralSources.map((o) => (
                <option key={o.value} value={o.value}>{o.label}</option>
              ))}
            </select>
          </Field>
        </Section>

        <Section title="Secure your account">
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
            <Field label="Password" htmlFor="password" hint="At least 8 characters">
              <input id="password" type="password" className="field-input" value={form.password} onChange={set('password')} placeholder="••••••••" autoComplete="new-password" minLength={8} maxLength={72} required />
            </Field>
            <Field label="Confirm password" htmlFor="confirmPassword">
              <input id="confirmPassword" type="password" className="field-input" value={form.confirmPassword} onChange={set('confirmPassword')} placeholder="••••••••" autoComplete="new-password" required />
            </Field>
          </div>
        </Section>

        <label className="flex items-start gap-2.5 text-[13px] text-warm-muted cursor-pointer">
          <input
            type="checkbox"
            checked={form.marketingOptIn}
            onChange={(e) => setForm((f) => ({ ...f, marketingOptIn: e.target.checked }))}
            className="mt-0.5 accent-[#4f46e5]"
          />
          Send me occasional product updates
        </label>

        {error && <p className="form-error" role="alert">{error}</p>}

        <button type="submit" className="btn-primary w-full justify-center" disabled={loading}>
          {loading ? <span className="spinner" /> : 'Create account'}
        </button>
      </form>
    </AuthCard>
  )
}
