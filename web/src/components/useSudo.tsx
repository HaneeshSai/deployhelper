import { useCallback, useState, type ReactNode } from 'react'
import { ApiError } from '../api'
import SudoPrompt from './SudoPrompt'

// Runs actions that may need root. Each action is tried without a password
// first: as root (or when the action doesn't need it) it just works, otherwise
// the agent answers "needs_root" and the sudo prompt opens. The password goes
// with that one retry and is never kept.
export function useSudo() {
  const [error, setError] = useState('')
  const [pending, setPending] = useState<{ title: string; run: (pw?: string) => Promise<void> } | null>(null)

  const act = useCallback((title: string, run: (pw?: string) => Promise<void>): Promise<void> => {
    setError('')
    return run().catch((err) => {
      if (err instanceof ApiError && err.code === 'needs_root') setPending({ title, run })
      else setError((err as Error).message)
    })
  }, [])

  const prompt: ReactNode = pending ? (
    <SudoPrompt
      title={pending.title}
      onCancel={() => setPending(null)}
      onSubmit={async (pw) => {
        await pending.run(pw)
        setPending(null)
      }}
    />
  ) : null

  return { act, error, setError, prompt }
}
