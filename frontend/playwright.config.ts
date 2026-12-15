import { defineConfig } from '@playwright/test'

const baseURL = 'http://127.0.0.1:4173'
export default defineConfig({
  testDir: process.env.LIVE_TEST === '1' ? './tests/live' : './tests/browser',
  workers: 2,
  timeout: 20000,
  use: { baseURL, serviceWorkers: 'block', trace: 'retain-on-failure' },
  webServer: {
    command: 'npm run preview -- --host 127.0.0.1 --port 4173 --strictPort',
    url: baseURL,
  },
})
