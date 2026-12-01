// Shown when the console is opened over plain HTTP from another machine: the
// password and the session cookie then cross the network unencrypted, where
// anyone on the path can read them. A loopback address (or an SSH tunnel to one)
// is fine, and so is HTTPS.
export function isInsecure(): boolean {
  const { protocol, hostname } = window.location
  if (protocol !== 'http:') return false
  return !['localhost', '127.0.0.1', '[::1]', '::1'].includes(hostname)
}

export default function InsecureBanner() {
  if (!isInsecure()) return null
  return (
    <p className="callout" role="alert">
      This connection isn't encrypted. Your password and session can be read by anyone on the network between you and the
      server. Open the console through an SSH tunnel (<code>ssh -L 8099:127.0.0.1:8099 you@server</code>, then
      <code> http://localhost:8099</code>) or put it behind HTTPS.
    </p>
  )
}
