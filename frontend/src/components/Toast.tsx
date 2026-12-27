import { useEffect } from 'react'
import { CircleAlert, CircleCheck } from 'lucide-react'

export interface Notice {
  text: string
  isError?: boolean
}

/** A small message that closes by itself. Every new notice object starts the time again. */
export function Toast({ notice, onClose }: { notice: Notice; onClose: () => void }) {
  useEffect(() => {
    const timer = setTimeout(onClose, notice.isError ? 6000 : 2500)
    return () => clearTimeout(timer)
    // onClose is a new function on every render and must not restart the time.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [notice])

  const Icon = notice.isError ? CircleAlert : CircleCheck

  return (
    <div
      role={notice.isError ? 'alert' : 'status'}
      className="pointer-events-none fixed inset-x-4 bottom-6 z-50 flex justify-center"
    >
      <p className="flex items-center gap-2 rounded-2xl bg-slate-950 px-5 py-3 text-sm font-medium text-white shadow-2xl ring-1 ring-white/20">
        <Icon className={`h-5 w-5 shrink-0 ${notice.isError ? 'text-rose-400' : 'text-emerald-400'}`} />
        {notice.text}
      </p>
    </div>
  )
}
