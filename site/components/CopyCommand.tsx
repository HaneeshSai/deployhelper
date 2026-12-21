'use client'

import { useState } from 'react'

export function CopyCommand({ command }: { command: string }) {
  const [copied, setCopied] = useState(false)

  async function copy() {
    try {
      await navigator.clipboard.writeText(command)
      setCopied(true)
      setTimeout(() => setCopied(false), 1600)
    } catch {
      // Clipboard access can be blocked; the command stays selectable.
    }
  }

  return (
    <div className="flex items-center gap-2 rounded-full bg-ink p-1.5 pl-5 text-cream sm:pl-6">
      <code className="min-w-0 flex-1 overflow-x-auto py-2 font-mono text-[13px] whitespace-nowrap [scrollbar-width:none]">
        {command}
      </code>
      <button
        type="button"
        onClick={copy}
        className={`h-11 shrink-0 rounded-full px-5 text-[0.9375rem] font-semibold text-ink transition-colors duration-300 ${
          copied ? 'bg-mint' : 'bg-lime hover:bg-cream'
        }`}
        aria-label="Copy the install command"
      >
        <span aria-live="polite">{copied ? 'Copied' : 'Copy'}</span>
      </button>
    </div>
  )
}
