import os from 'node:os'
import path from 'node:path'
import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

const api = process.env.API_TARGET ?? 'http://127.0.0.1:18080'
const server = {
  host: '0.0.0.0',
  port: 5180,
  proxy: { '/api': api },
  // IP addresses are always allowed; these cover Tailscale MagicDNS names.
  allowedHosts: ['.ts.net', os.hostname()],
}

export default defineConfig({
  plugins: [react(), tailwindcss()],
  // Logos stay files of their own, which keeps the script small.
  build: { assetsInlineLimit: 0 },
  resolve: { alias: { '@': path.resolve(import.meta.dirname, 'src') } },
  server,
  preview: server,
})
