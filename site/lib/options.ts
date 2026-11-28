// Values must match the allow-lists in agent/internal/api/register.go.
export const companySizes = [
  { value: '1', label: 'Just me' },
  { value: '2-10', label: '2–10 people' },
  { value: '11-50', label: '11–50 people' },
  { value: '51-200', label: '51–200 people' },
  { value: '201-1000', label: '201–1,000 people' },
  { value: '1000+', label: 'More than 1,000' },
]

export const useCases = [
  { value: 'personal', label: 'Personal projects' },
  { value: 'startup', label: 'A startup or SaaS product' },
  { value: 'agency', label: 'Agency or client work' },
  { value: 'internal', label: 'Internal company tools' },
  { value: 'learning', label: 'Learning' },
  { value: 'other', label: 'Something else' },
]

export const referralSources = [
  { value: 'search', label: 'Search engine' },
  { value: 'github', label: 'GitHub' },
  { value: 'twitter', label: 'X / Twitter' },
  { value: 'youtube', label: 'YouTube' },
  { value: 'reddit', label: 'Reddit' },
  { value: 'friend', label: 'Friend or colleague' },
  { value: 'other', label: 'Other' },
]
