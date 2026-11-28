// A radio group drawn as cards: a title and a one-line explanation per option.
export default function OptionCards<T extends string>({
  name,
  options,
  value,
  onChange,
}: {
  name: string
  options: { value: T; title: string; desc: string }[]
  value: T
  onChange: (v: T) => void
}) {
  return (
    <div className="method-picker" role="radiogroup">
      {options.map((o) => (
        <label key={o.value} className={value === o.value ? 'method active' : 'method'}>
          <input type="radio" name={name} checked={value === o.value} onChange={() => onChange(o.value)} />
          <span className="method-title">{o.title}</span>
          <span className="method-desc">{o.desc}</span>
        </label>
      ))}
    </div>
  )
}
