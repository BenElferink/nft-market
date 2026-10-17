import type { NextConfig } from "next";

const nextConfig: NextConfig = {
  // The Go admin process serves these files. Directory indexes
  // (`/login/` → `login/index.html`) match a standard file server.
  // Drill-down ids are client routes on that shell; see src/lib/routes.ts.
  output: "export",
  trailingSlash: true,
};

export default nextConfig;
