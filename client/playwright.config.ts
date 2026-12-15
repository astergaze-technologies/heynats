import { defineConfig, devices } from '@playwright/test';

// Smoke tests against the real app and the 3-node Docker cluster
// (`make cluster-up`). The client must be built first: Go embeds client/dist.
export default defineConfig({
  testDir: 'e2e',
  retries: process.env.CI ? 1 : 0,
  use: { baseURL: 'http://localhost:5000', trace: 'retain-on-failure' },
  projects: [{ name: 'chromium', use: devices['Desktop Chrome'] }],
  webServer: {
    command: 'go run .',
    cwd: '..',
    url: 'http://localhost:5000',
    reuseExistingServer: !process.env.CI,
    timeout: 120_000,
  },
});
