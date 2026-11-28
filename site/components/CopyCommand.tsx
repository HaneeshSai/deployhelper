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
    <div className="code-block flex items-stretch">
      <div className="flex-1 px-6 py-5 overflow-x-auto whitespace-nowrap">
        <span className="text-warm-subtle select-none">$ </span>
        {command}
      </div>
      <button
        onClick={copy}
        className="px-5 text-[12px] font-medium text-[#8b949e] hover:text-white border-l border-[#21262d] transition-colors"
        aria-label="Copy the install command"
      >
        {copied ? 'Copied' : 'Copy'}
      </button>
    </div>
  )
}
