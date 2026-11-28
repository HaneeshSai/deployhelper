export default function AuthLayout({ children }: { children: React.ReactNode }) {
  // m-auto centres a short card and lets a tall one scroll instead of clipping.
  return (
    <div className="min-h-screen flex p-6">
      <div className="m-auto w-full flex justify-center py-6">{children}</div>
    </div>
  )
}
