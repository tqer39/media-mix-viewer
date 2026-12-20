import preact from "@preact/preset-vite";
import { defineConfig } from "vitest/config";

// During `pnpm dev`, API calls go to a locally running server. Point MMV_DEV_API at
// another address if it does not listen on the default port.
const apiTarget = process.env.MMV_DEV_API ?? "http://localhost:8080";

export default defineConfig({
  plugins: [preact()],
  server: {
    proxy: { "/api": apiTarget, "/healthz": apiTarget },
  },
  build: { target: "es2022" },
  test: { environment: "jsdom", setupFiles: ["src/test-setup.ts"] },
});
