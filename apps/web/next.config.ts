import type { NextConfig } from "next";
import { assertSafeEnv } from "./env-guard.mjs";

assertSafeEnv();

const nextConfig: NextConfig = {
  // Keep repository guidance centralized at the workspace root.
  agentRules: false,
  // Catalog media uses direct browser delivery with local stock-art fallback.
  // Keep the billed arbitrary-CID Next optimizer endpoint disabled.
  images: { unoptimized: true },
  transpilePackages: ["@aggro/types", "@aggro/tx", "@aggro/api"],
  allowedDevOrigins: ["127.0.0.1"],
  async headers() {
    return [
      {
        source: "/:path*",
        headers: [
          { key: "X-Content-Type-Options", value: "nosniff" },
          { key: "Referrer-Policy", value: "strict-origin-when-cross-origin" },
        ],
      },
    ];
  },
};

export default nextConfig;
