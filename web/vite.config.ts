import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'

// Dev: the UI runs on :3000 and proxies every server route to a local `avalok` on :8080.
const backend = { target: 'http://localhost:8080', changeOrigin: true, ws: true }

export default defineConfig({
  plugins: [react(), tailwindcss()],
  server: {
    port: 3000,
    proxy: {
      '/api': backend,
      '/auth': backend,
      '/agent': backend,
      '/healthz': backend,
    },
  },
  build: {
    outDir: 'dist',
    assetsDir: '.',
  },
})
