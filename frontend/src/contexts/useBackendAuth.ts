import { createContext, useContext } from 'react'

export interface BackendAuthValue {
  /** The account name, or null when not logged in. */
  accountName: string | null
  /** Whether the account is a maintainer. */
  isMaintainer: boolean
  /** The providers offered by the backend (both credentials set). */
  logins: string[]
  isLoading: boolean
  /** The error of the last logout attempt, if any. */
  logoutError: string | null
  refresh: () => void
  logout: () => Promise<void>
}

export const BackendAuthContext = createContext<BackendAuthValue | null>(null)

export function useBackendAuth(): BackendAuthValue {
  const ctx = useContext(BackendAuthContext)
  if (!ctx) throw new Error('useBackendAuth must be used within BackendAuthProvider')
  return ctx
}
