import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import './index.css'
import App from './App.tsx'
import { getInitialTheme } from './lib/theme'

// Here, because every page can be the first one that is opened.
document.documentElement.classList.toggle('dark', getInitialTheme() === 'dark')

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <App />
  </StrictMode>,
)
