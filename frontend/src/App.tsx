import { BrowserRouter, Route, Routes } from 'react-router-dom'

import { AuthProvider } from './contexts/AuthContext'
import { BackendAuthProvider } from './contexts/BackendAuthContext'
import { HAS_BACKEND } from './lib/env'
import { AddHoldPage } from './pages/AddHoldPage'
import { HomePage } from './pages/HomePage'
import { ReviewPage } from './pages/ReviewPage'

// Match Vite base (e.g. /holds-dataset-hub/ in production) so routes work when app is served from a subpath
const basename = import.meta.env.BASE_URL.replace(/\/$/, '') || '/'

function App() {
  return (
    <AuthProvider>
      <BackendAuthProvider>
        <BrowserRouter basename={basename}>
          <Routes>
            <Route path="/" element={<HomePage />} />
            <Route path="/add-hold" element={<AddHoldPage />} />
            {HAS_BACKEND && <Route path="/review" element={<ReviewPage />} />}
          </Routes>
        </BrowserRouter>
      </BackendAuthProvider>
    </AuthProvider>
  )
}

export default App
