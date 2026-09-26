import type { NextConfig } from "next";

const nextConfig: NextConfig = {
  transpilePackages: ["@aggro/types", "@aggro/tx", "@aggro/adapters", "@aggro/indexer"],
  serverExternalPackages: ["@evolution-sdk/evolution", "firebase-admin", "@vercel/queue"],
  allowedDevOrigins: ["127.0.0.1"],
};

export default nextConfig;
