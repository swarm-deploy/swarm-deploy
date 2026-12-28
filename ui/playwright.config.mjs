import { defineConfig } from "@playwright/test";

export default defineConfig({
  testDir: "./visual",
  testMatch: "**/*.visual.mjs",
  snapshotPathTemplate: "{testDir}/snapshots/{arg}{ext}",
  updateSnapshots: "none",
  use: {
    baseURL: "http://127.0.0.1:4173",
    timezoneId: "Europe/Moscow",
    locale: "ru-RU",
    colorScheme: "dark",
    reducedMotion: "reduce",
    launchOptions: { executablePath: process.env.CHROMIUM_PATH },
  },
  webServer: {
    command: "vite preview --host 127.0.0.1 --port 4173 --strictPort",
    url: "http://127.0.0.1:4173",
  },
});
