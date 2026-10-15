import type { NextConfig } from "next";

const nextConfig: NextConfig = {
  // Catalog media is fetched by the browser. Disable the billed arbitrary-CID
  // optimizer endpoint until a server-verified thumbnail allowlist exists.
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
