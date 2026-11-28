const API_URL = process.env.NEXT_PUBLIC_API_URL ?? ''
export const DASHBOARD_URL = process.env.NEXT_PUBLIC_DASHBOARD_URL ?? '/'

// postAuth calls the agent's auth API and returns nothing on success. It throws
// an Error whose message is safe to show to the user.
export async function postAuth(mode: 'login' | 'register', body: object): Promise<void> {
  let res: Response
  try {
    res = await fetch(`${API_URL}/api/auth/${mode}`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      credentials: 'include',
      body: JSON.stringify(body),
    })
  } catch {
    throw new Error("Couldn't reach the server. Is the agent running?")
  }
  const data = await res.json().catch(() => ({}))
  if (!res.ok) throw new Error(data.error ?? `Request failed (${res.status})`)
}
