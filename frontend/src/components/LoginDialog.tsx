import { useEffect, useId, useRef } from 'react'

import { useBackendAuth } from '../contexts/useBackendAuth'
import { LoginButtons } from './LoginMenu'

interface LoginDialogProps {
  /** The hold to return to after the login. */
  hold: number
  onClose: () => void
}

/** Shown when a visitor without an account has used all votes. */
export function LoginDialog({ hold, onClose }: LoginDialogProps) {
  const { logins } = useBackendAuth()
  const ref = useRef<HTMLDialogElement>(null)
  const titleId = useId()

  useEffect(() => {
    ref.current?.showModal()
  }, [])

  return (
    <dialog
      ref={ref}
      aria-labelledby={titleId}
      onClose={onClose}
      onClick={(event) => {
        // A click on the dialog element itself is a click next to its content.
        if (event.target === event.currentTarget) event.currentTarget.close()
      }}
      className="m-auto w-[calc(100%-2rem)] max-w-md rounded-3xl border border-slate-200/80 bg-white text-slate-900 shadow-2xl backdrop:bg-slate-950/60 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
    >
      <div className="p-6">
        <h2 id={titleId} className="text-xl font-semibold">
          You have used your 5 free votes
        </h2>
        <p className="mt-2 text-sm text-slate-600 dark:text-slate-300">
          {logins.length > 0
            ? 'Log in or sign up to vote on as many holds as you like. Your votes so far are kept.'
            : 'Logging in to vote on more holds is not available at the moment. Your votes so far are kept.'}
        </p>
        <div className="mt-5 flex flex-wrap items-center gap-3">
          <LoginButtons hold={hold} />
          <button
            type="button"
            onClick={() => ref.current?.close()}
            className="rounded-full px-4 py-2 text-sm font-medium text-slate-500 hover:text-slate-950 dark:text-slate-400 dark:hover:text-white"
          >
            {logins.length > 0 ? 'Not now' : 'Close'}
          </button>
        </div>
      </div>
    </dialog>
  )
}
