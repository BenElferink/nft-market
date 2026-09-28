import { defineConfig } from "vitest/config";
import react from "@vitejs/plugin-react";
import path from "node:path";

export default defineConfig({
  plugins: [react()],
  test: {
    environment: "jsdom",
    setupFiles: ["./vitest.setup.ts"],
    include: [
      "packages/**/*.test.ts",
      "packages/**/*.test.tsx",
      "apps/web/src/**/*.test.ts",
      "apps/web/src/**/*.test.tsx",
      "apps/indexer/src/**/*.test.ts",
    ],
    exclude: ["**/node_modules/**", "**/e2e/**"],
  },
  resolve: {
    alias: {
      "@aggro/types": path.resolve(__dirname, "packages/types/src/index.ts"),
      "@aggro/tx/build": path.resolve(__dirname, "packages/tx/src/build-tx.ts"),
      "@aggro/tx/venue-spend": path.resolve(__dirname, "packages/tx/src/venue-spend.ts"),
      "@aggro/tx/evolution": path.resolve(__dirname, "packages/tx/src/evolution.ts"),
      "@aggro/tx/scripts": path.resolve(__dirname, "packages/tx/src/scripts.ts"),
      "@aggro/tx/plutus-data": path.resolve(__dirname, "packages/tx/src/plutus-data.ts"),
      "@aggro/tx/witness": path.resolve(__dirname, "packages/tx/src/witness.ts"),
      "@aggro/tx": path.resolve(__dirname, "packages/tx/src/index.ts"),
      "@aggro/adapters": path.resolve(__dirname, "packages/adapters/src/index.ts"),
      "@aggro/indexer": path.resolve(__dirname, "packages/indexer/src/index.ts"),
      "@": path.resolve(__dirname, "apps/web/src"),
    },
  },
});
