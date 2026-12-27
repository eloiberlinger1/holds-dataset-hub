import { useEffect, useRef, useState } from 'react'
import { ChevronDown, LogOut } from 'lucide-react'
import { Link } from 'react-router-dom'

import { loginUrl } from '../lib/api'
import { useBackendAuth } from '../contexts/useBackendAuth'
import { HuggingFaceLogo } from './HuggingFaceLogo'

interface LoginMenuProps {
  /** The hold to return to after the login. */
  hold?: number
}

const providerLabels: Record<string, string> = {
  huggingface: 'Hugging Face',
  google: 'Google',
}

/** The login area of the top bar: a "Log in" menu or the account name with "Log out". */
export function LoginMenu({ hold }: LoginMenuProps) {
  const { accountName, isMaintainer, logins, logout, isLoading, logoutError } = useBackendAuth()
  const [menuOpen, setMenuOpen] = useState(false)
  const buttonRef = useRef<HTMLButtonElement>(null)
  const menuRef = useRef<HTMLDivElement>(null)

  // Close the menu with Escape, and return focus to the button.
  useEffect(() => {
    if (!menuOpen) return
    function onKeyDown(event: KeyboardEvent) {
      if (event.key === 'Escape') {
        setMenuOpen(false)
        buttonRef.current?.focus()
      }
    }
    document.addEventListener('keydown', onKeyDown)
    return () => document.removeEventListener('keydown', onKeyDown)
  }, [menuOpen])

  if (isLoading) {
    return null
  }

  if (accountName) {
    return (
      <div className="flex flex-col items-end gap-1">
        <div className="flex items-center gap-2 rounded-full border border-emerald-400/30 bg-emerald-500/10 px-3 py-1.5 text-sm text-emerald-800 dark:text-emerald-300">
          {isMaintainer && (
            <Link
              to="/review"
              className="mr-1 rounded-full border border-emerald-500/40 px-2 py-1 text-xs font-medium hover:bg-emerald-500/10"
            >
              Review votes
            </Link>
          )}
          <span className="font-medium">{accountName}</span>
          <button
            type="button"
            onClick={() => void logout()}
            className="ml-1 inline-flex items-center gap-1 rounded-full border border-emerald-500/40 px-2 py-1 text-xs font-medium hover:bg-emerald-500/10"
          >
            <LogOut className="h-3 w-3" />
            Log out
          </button>
        </div>
        {logoutError && (
          <p role="alert" className="text-xs text-rose-500">{logoutError}</p>
        )}
      </div>
    )
  }

  if (logins.length === 0) {
    return null
  }

  return (
    <div className="relative">
      <button
        ref={buttonRef}
        type="button"
        aria-expanded={menuOpen}
        aria-haspopup="menu"
        onClick={() => setMenuOpen((open) => !open)}
        className="inline-flex items-center gap-2 rounded-full border border-slate-300/80 bg-white/70 px-4 py-2 text-sm font-medium text-slate-700 shadow-sm hover:border-sky-400 hover:text-sky-700 dark:border-slate-700 dark:bg-slate-950/60 dark:text-slate-200 dark:hover:border-sky-500 dark:hover:text-sky-300"
      >
        Log in
        <ChevronDown className="h-3.5 w-3.5" />
      </button>
      {menuOpen && (
        <>
          <button
            type="button"
            className="fixed inset-0 cursor-default"
            aria-label="Close menu"
            tabIndex={-1}
            onClick={() => setMenuOpen(false)}
          />
          <div
            ref={menuRef}
            role="menu"
            className="absolute right-0 z-50 mt-2 w-56 rounded-2xl border border-slate-200 bg-white py-1 shadow-lg dark:border-slate-700 dark:bg-slate-900"
          >
            {logins.map((provider) => (
              <a
                key={provider}
                role="menuitem"
                href={loginUrl(provider, hold)}
                className="flex items-center gap-2.5 px-4 py-2.5 text-sm text-slate-700 hover:bg-slate-50 focus:bg-slate-50 dark:text-slate-200 dark:hover:bg-slate-800 dark:focus:bg-slate-800"
                onClick={() => setMenuOpen(false)}
              >
                {provider === 'huggingface' && <HuggingFaceLogo />}
                Continue with {providerLabels[provider] ?? provider}
              </a>
            ))}
          </div>
        </>
      )}
    </div>
  )
}

/** The login buttons shown when the votes are used up. */
export function LoginButtons({ hold }: { hold?: number }) {
  const { logins } = useBackendAuth()

  if (logins.length === 0) {
    return null
  }

  return (
    <div className="flex flex-wrap gap-2">
      {logins.map((provider) => (
        <a
          key={provider}
          href={loginUrl(provider, hold)}
          className="inline-flex items-center gap-2 rounded-full border border-slate-300/80 bg-white px-4 py-2 text-sm font-medium text-slate-700 shadow-sm hover:border-sky-400 hover:text-sky-700 dark:border-slate-700 dark:bg-slate-950/60 dark:text-slate-200 dark:hover:border-sky-500 dark:hover:text-sky-300"
        >
          {provider === 'huggingface' && <HuggingFaceLogo />}
          Continue with {providerLabels[provider] ?? provider}
        </a>
      ))}
    </div>
  )
}
