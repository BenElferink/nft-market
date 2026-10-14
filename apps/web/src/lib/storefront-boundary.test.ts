// @vitest-environment node
import { readFileSync, readdirSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";

const root = fileURLToPath(new URL("../../../../", import.meta.url));
const webRoot = path.join(root, "apps/web");
function files(directory: string): string[] {
  return readdirSync(directory, { withFileTypes: true }).flatMap(entry => {
    const filename = path.join(directory, entry.name);
    return entry.isDirectory() ? files(filename) : [filename];
  });
}
const sources = files(path.join(webRoot, "src")).filter(filename => /\.tsx?$/.test(filename) && !/\.test\.tsx?$/.test(filename));

describe("storefront-only deployment boundary", () => {
  it("keeps database, indexer, and private provider runtimes out of storefront source and dependencies", () => {
    const forbidden = /(?:from\s+|import\(\s*|import\s+)["'](@aggro\/(?:indexer|adapters)(?:\/[^"']*)?|@aggro\/tx\/(?:evolution|provider-network))["']/g;
    const violations = sources.flatMap(filename => [...readFileSync(filename, "utf8").matchAll(forbidden)].map(match => `${path.relative(root, filename)} imports ${match[1]}`));
    expect(violations).toEqual([]);
    const manifest = JSON.parse(readFileSync(path.join(webRoot, "package.json"), "utf8")) as { dependencies: Record<string, string> };
    expect(Object.keys(manifest.dependencies).filter(name => ["@aggro/indexer", "@aggro/adapters", "pg", "ws"].includes(name))).toEqual([]);
  });

  it("requires only the two documented public configuration variables", () => {
    const documented = [...readFileSync(path.join(root, ".env.example"), "utf8").matchAll(/^([A-Z][A-Z0-9_]*)=/gm)].map(match => match[1]);
    expect(documented.sort()).toEqual(["NEXT_PUBLIC_API_URL", "NEXT_PUBLIC_NETWORK"]);
    const allowed = new Set(["NEXT_PUBLIC_API_URL", "NEXT_PUBLIC_NETWORK", "NODE_ENV", "VERCEL_ENV", "VERCEL_URL", "VERCEL_PROJECT_PRODUCTION_URL"]);
    const violations = sources.flatMap(filename => [...readFileSync(filename, "utf8").matchAll(/process\.env\.([A-Z][A-Z0-9_]*)/g)].filter(match => !allowed.has(match[1])).map(match => `${path.relative(root, filename)} reads ${match[1]}`));
    expect(violations).toEqual([]);
  });

  it("routes every business request through the public backend", () => {
    const localBusinessReads = sources.filter(filename => /\bfetch\s*\(\s*["'`]\/api\//.test(readFileSync(filename, "utf8"))).map(filename => path.relative(root, filename));
    expect(localBusinessReads).toEqual([]);
    const businessRoutes = sources.filter(filename => filename.endsWith("route.ts") && filename.includes(`${path.sep}app${path.sep}api${path.sep}`) && !filename.includes(`${path.sep}api${path.sep}art${path.sep}`)).map(filename => path.relative(root, filename));
    expect(businessRoutes).toEqual([]);
  });
});
