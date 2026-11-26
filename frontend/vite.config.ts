/// <reference types="vitest/config" />
import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

// Ports avoid 5173/8080, which another local project uses (SYSTEMS.md DEC-010).
// docker compose sets TM_FRONTEND_HOST=0.0.0.0 and TM_API_TARGET=http://api:18080.
const host = process.env.TM_FRONTEND_HOST ?? '127.0.0.1'
const apiTarget = process.env.TM_API_TARGET ?? 'http://127.0.0.1:18080'

export default defineConfig({
  plugins: [react(), tailwindcss()],
  server: {
    host,
    port: 15173,
    strictPort: true,
    proxy: {
      '/api': { target: apiTarget, changeOrigin: false },
    },
  },
  preview: { host: '127.0.0.1', port: 15174, strictPort: true },
  test: {
    environment: 'jsdom',
    setupFiles: ['./src/test/setup.ts'],
    css: false,
  },
})
