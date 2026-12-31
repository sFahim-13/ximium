import preact from '@preact/preset-vite'
import { defineConfig } from 'vite'

export default defineConfig({
  plugins: [preact()],
  build: { target: ['chrome120', 'safari16'], emptyOutDir: false, chunkSizeWarningLimit: 800, modulePreload: { polyfill: false } },
  server: { proxy: { '/rpc': 'http://127.0.0.1:7420', '/events': 'http://127.0.0.1:7420', '/icon': 'http://127.0.0.1:7420' } },
})
