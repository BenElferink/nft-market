import type { NextConfig } from "next";

const nextConfig: NextConfig = {
  // Catalog media uses direct browser delivery or optional public-provider previews.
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
