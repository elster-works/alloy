import { defineConfig } from "@playwright/test"

export default defineConfig({
  testDir: ".",
  outputDir: "../test-results",
  workers: 1,
  forbidOnly: true,
  reporter: "list",
  use: {
    baseURL: process.env.FUNKBILD_E2E_URL,
    // The upload and playback workflow needs H.264 and AAC.
    launchOptions: process.env.CHROMIUM_PATH
      ? { executablePath: process.env.CHROMIUM_PATH }
      : { channel: "chrome" },
    locale: "en-US",
    screenshot: "only-on-failure",
    trace: "retain-on-failure",
  },
})
