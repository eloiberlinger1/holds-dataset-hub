export const THEME_STORAGE_KEY = 'settersoft-registry.theme'

export function getInitialTheme(): 'light' | 'dark' {
  const stored = window.localStorage.getItem(THEME_STORAGE_KEY)
  if (stored === 'light' || stored === 'dark') return stored
  return window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light'
}
