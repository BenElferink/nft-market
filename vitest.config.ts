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
    ],
    exclude: ["**/node_modules/**", "**/e2e/**"],
  },
  resolve: {
    alias: {
      "@aggro/types": path.resolve(__dirname, "packages/types/src/index.ts"),
      "@aggro/tx/approved-release": path.resolve(__dirname, "packages/tx/src/approved-release.ts"),
      "@aggro/tx/staged-recovery": path.resolve(__dirname, "packages/tx/src/staged-recovery.ts"),
      "@aggro/tx/registry-build": path.resolve(__dirname, "packages/tx/src/registry-build.ts"),
      "@aggro/tx/address": path.resolve(__dirname, "packages/tx/src/address.ts"),
      "@aggro/tx/public-provider": path.resolve(__dirname, "packages/tx/src/public-provider.ts"),
      "@aggro/tx/build": path.resolve(__dirname, "packages/tx/src/build-tx.ts"),
      "@aggro/tx/venue-spend": path.resolve(__dirname, "packages/tx/src/venue-spend.ts"),
      "@aggro/tx/evolution": path.resolve(__dirname, "packages/tx/src/evolution.ts"),
      "@aggro/tx/scripts": path.resolve(__dirname, "packages/tx/src/scripts.ts"),
      "@aggro/tx/plutus-data": path.resolve(__dirname, "packages/tx/src/plutus-data.ts"),
      "@aggro/tx/witness": path.resolve(__dirname, "packages/tx/src/witness.ts"),
      "@aggro/tx": path.resolve(__dirname, "packages/tx/src/index.ts"),
      "@": path.resolve(__dirname, "apps/web/src"),
    },
  },
});
