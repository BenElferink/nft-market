import type { NextConfig } from "next";

const nextConfig: NextConfig = {
  transpilePackages: ["@aggro/types", "@aggro/tx", "@aggro/adapters", "@aggro/indexer"],
  serverExternalPackages: ["@evolution-sdk/evolution", "pg"],
  allowedDevOrigins: ["127.0.0.1"],
  async headers() {
    return [
      {
        source: "/:path*",
        headers: [
          { key: "X-Content-Type-Options", value: "nosniff" },
          { key: "Referrer-Policy", value: "strict-origin-when-cross-origin" },
          { key: "Content-Security-Policy", value: "frame-ancestors 'none'" },
        ],
      },
    ];
  },
};

export default nextConfig;
