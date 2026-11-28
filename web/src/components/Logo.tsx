export function Logo() {
  return (
    <div className="logo">
      <div className="logo-mark">
        <svg width="15" height="15" viewBox="0 0 18 18" fill="none">
          <path d="M3 4l6 5-6 5" stroke="white" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round" />
          <path d="M10.5 14.5H15" stroke="white" strokeWidth="2.2" strokeLinecap="round" />
        </svg>
      </div>
      <span className="logo-text">deployhelper</span>
      <span className="logo-badge">console</span>
    </div>
  )
}
