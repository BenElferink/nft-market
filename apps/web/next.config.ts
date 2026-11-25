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
  // The cart is a drawer opened from the header, not a page. Redirect before rendering so
  // a bookmarked or shared /cart gets a real 307 to the home page, not a streamed 200.
  async redirects() {
    return [{ source: "/cart", destination: "/", permanent: false }];
  },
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
