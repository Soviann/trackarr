import { defineConfig } from 'vitest/config'
import preact from '@preact/preset-vite'

export default defineConfig({
  plugins: [preact({ devToolsEnabled: false })],
  resolve: {
    alias: {
      react: 'preact/compat',
      'react-dom': 'preact/compat',
    },
  },
  test: {
    environment: 'jsdom',
    setupFiles: ['./vitest.setup.ts'],
    // Reuse worker threads + jsdom across files via VM context isolation to avoid 75 fork spawns / worker startup timeouts
    pool: 'vmThreads',
    // Cap worker count so parallel jsdom environments don't exhaust Docker VM memory/swap
    maxWorkers: 2,
    css: { modules: { classNameStrategy: 'non-scoped' } },
    server: {
      deps: {
        inline: ['zustand'],
      },
    },
  },
})
