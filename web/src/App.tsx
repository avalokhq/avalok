import { lazy, Suspense } from 'react'
import { Route, Routes } from 'react-router-dom'
import SessionGate from './components/Layout/SessionGate'
import AppShell from './components/Layout/AppShell'
import RequireAccess, { HomeRoute } from './components/Layout/RequireAccess'
import Spinner from './components/ui/Spinner'
import LoginPage from './pages/LoginPage'
import PasswordLinkPage from './pages/PasswordLinkPage'
import CatalogPage from './pages/CatalogPage'
import ServicePage from './pages/ServicePage'
import ProfilePage from './pages/ProfilePage'
import NotFoundPage from './pages/NotFoundPage'

// Heavier pages load on demand.
const TailPage = lazy(() => import('./pages/TailPage'))
const ProductsPage = lazy(() => import('./pages/ProductsPage'))
const ProductPage = lazy(() => import('./pages/ProductPage'))
const FilesPage = lazy(() => import('./pages/FilesPage'))
const FleetPage = lazy(() => import('./pages/FleetPage'))
const AdminPage = lazy(() => import('./pages/AdminPage'))

function Lazy({ children }: { children: React.ReactNode }) {
  return <Suspense fallback={<Spinner />}>{children}</Suspense>
}

export default function App() {
  return (
    <Routes>
      <Route path="/login" element={<LoginPage />} />
      <Route path="/invite/:token" element={<PasswordLinkPage kind="invite" />} />
      <Route path="/reset/:token" element={<PasswordLinkPage kind="reset" />} />
      <Route
        element={
          <SessionGate>
            <AppShell />
          </SessionGate>
        }
      >
        <Route path="/profile" element={<ProfilePage />} />
        <Route element={<RequireAccess />}>
          <Route index element={<HomeRoute catalog={<CatalogPage />} />} />
          <Route path="/products" element={<Lazy><ProductsPage /></Lazy>} />
          <Route path="/products/:id" element={<Lazy><ProductPage /></Lazy>} />
          <Route path="/tail" element={<Lazy><TailPage /></Lazy>} />
          <Route path="/files" element={<Lazy><FilesPage /></Lazy>} />
        </Route>
        <Route element={<RequireAccess need="catalog" />}>
          <Route path="/services/:id" element={<ServicePage />} />
        </Route>
        <Route element={<RequireAccess need="fleet" />}>
          <Route path="/fleet" element={<Lazy><FleetPage /></Lazy>} />
        </Route>
        <Route element={<RequireAccess need="admin" />}>
          <Route path="/admin" element={<Lazy><AdminPage /></Lazy>} />
        </Route>
        <Route path="*" element={<NotFoundPage />} />
      </Route>
    </Routes>
  )
}
