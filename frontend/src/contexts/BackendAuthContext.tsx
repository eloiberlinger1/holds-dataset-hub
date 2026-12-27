import { useCallback, useEffect, useState } from 'react'

import { fetchMe, logout as apiLogout } from '../lib/api'
import { HAS_BACKEND } from '../lib/env'
import { BackendAuthContext } from './useBackendAuth'

import type { BackendAuthValue } from './useBackendAuth'

export function BackendAuthProvider({ children }: { children: React.ReactNode }) {
  const [state, setState] = useState<{
    accountName: string | null
    isMaintainer: boolean
    logins: string[]
    isLoading: boolean
    logoutError: string | null
  }>({
    accountName: null,
    isMaintainer: false,
    logins: [],
    isLoading: HAS_BACKEND,
    logoutError: null,
  })

  const refresh = useCallback(() => {
    if (!HAS_BACKEND) return
    fetchMe()
      .then((me) => {
        setState((s) => ({
          ...s,
          accountName: me.account?.name ?? null,
          isMaintainer: me.account?.is_maintainer ?? false,
          logins: me.logins,
          isLoading: false,
        }))
      })
      .catch(() => {
        setState((s) => ({
          ...s,
          accountName: null,
          isMaintainer: false,
          logins: [],
          isLoading: false,
        }))
      })
  }, [])

  useEffect(() => {
    if (!HAS_BACKEND) return
    refresh()
  }, [refresh])

  async function logout() {
    try {
      await apiLogout()
      setState((s) => ({ ...s, logoutError: null }))
      refresh()
    } catch (err) {
      setState((s) => ({
        ...s,
        logoutError: err instanceof Error ? err.message : 'Could not log out. Please try again.',
      }))
    }
  }

  const value: BackendAuthValue = {
    accountName: state.accountName,
    isMaintainer: state.isMaintainer,
    logins: state.logins,
    isLoading: state.isLoading,
    logoutError: state.logoutError,
    refresh,
    logout,
  }

  return <BackendAuthContext.Provider value={value}>{children}</BackendAuthContext.Provider>
}
