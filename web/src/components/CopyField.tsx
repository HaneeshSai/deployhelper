import { useRef, useState } from 'react'
import { copyText } from '../copy'

export default function CopyField({ label, value }: { label: string; value: string }) {
  const [state, setState] = useState<'idle' | 'copied' | 'failed'>('idle')
  const input = useRef<HTMLInputElement>(null)

  async function copy() {
    const ok = await copyText(value)
    if (!ok) input.current?.select() // leave it selected so Ctrl+C works
    setState(ok ? 'copied' : 'failed')
    setTimeout(() => setState('idle'), ok ? 1500 : 4000)
  }

  return (
    <div className="copy-field">
      <span className="label">{label}</span>
      <input ref={input} readOnly value={value} onFocus={(e) => e.currentTarget.select()} />
      <button className="ghost" type="button" onClick={copy}>
        {state === 'copied' ? 'Copied' : state === 'failed' ? 'Press Ctrl+C' : 'Copy'}
      </button>
    </div>
  )
}
