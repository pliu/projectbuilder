import { defineConfig } from "@playwright/test";

// `make e2e` builds the server that these tests start.
export default defineConfig({
  testDir: "e2e",
  fullyParallel: true,
  forbidOnly: true,
  timeout: 90_000,
  expect: { timeout: 20_000 },
  reporter: "list",
  use: {
    channel: "chrome", // the installed browser
    // Nothing leaves the computer, even if the app tries: no proxy listens here.
    proxy: { server: "http://127.0.0.1:9", bypass: "127.0.0.1" },
    trace: "retain-on-failure",
    locale: "en-US",
  },
});
