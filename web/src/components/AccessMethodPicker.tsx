import type { AccessMethod } from '../types'

const OPTIONS: { value: AccessMethod; title: string; desc: string }[] = [
  { value: 'none', title: 'Public repository', desc: 'Anyone can clone it. No credentials needed.' },
  {
    value: 'ssh',
    title: 'SSH deploy key (recommended)',
    desc: 'A read-only key made for this app only. Works on GitHub, GitLab and Bitbucket.',
  },
  {
    value: 'token',
    title: 'Access token',
    desc: 'A personal access token over HTTPS. Easy to paste, but it expires and can reach more than one repository.',
  },
  {
    value: 'system',
    title: 'Git access already on this server',
    desc: 'Uses the SSH key and stored credentials already on this server. For an existing project that is the user who owns its folder, the way pulling by hand works. Nothing new to set up on GitHub.',
  },
]

export default function AccessMethodPicker({
  value,
  onChange,
}: {
  value: AccessMethod
  onChange: (m: AccessMethod) => void
}) {
  return (
    <div className="method-picker" role="radiogroup" aria-label="Repository access">
      {OPTIONS.map((o) => (
        <label key={o.value} className={value === o.value ? 'method active' : 'method'}>
          <input
            type="radio"
            name="accessMethod"
            checked={value === o.value}
            onChange={() => onChange(o.value)}
          />
          <span className="method-title">{o.title}</span>
          <span className="method-desc">{o.desc}</span>
        </label>
      ))}
    </div>
  )
}
