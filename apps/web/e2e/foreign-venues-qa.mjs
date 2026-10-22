// Opt-in loopback UI harness. Only a disposable source copy receives the mock
// wallet and readiness provider; production sources and gates stay unchanged.
import { createRequire } from "node:module";
import { resolve } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { cp, mkdtemp, symlink, writeFile, rename, rm, access, readFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import http from "node:http";

if (process.env.NFT_MARKET_PRIVATE_VENUE_BROWSER_QA !== "true")
  throw new Error("Explicit private venue browser QA opt-in is required.");
const sourceRoot = fileURLToPath(new URL("../../..", import.meta.url));
const apiPort = Number(process.env.PLAYWRIGHT_API_PORT ?? 43210);
const webPort = Number(process.env.PLAYWRIGHT_PUBLIC_WEB_PORT ?? 43211);
if (![apiPort, webPort].every(port => Number.isInteger(port) && port > 1024 && port <= 65535) || apiPort === webPort)
  throw new Error("Distinct nonprivileged private QA ports are required.");
const root = await mkdtemp(resolve(tmpdir(), "aggro-venues-qa-"));
let app, server, closing = false;
async function close() {
  if (closing) return;
  closing = true;
  server?.closeAllConnections();
  server?.close();
  if (app) await app.close().catch(() => {});
  await rm(root, { recursive: true, force: true });
}
for (const signal of ["SIGTERM", "SIGINT"])
  process.once(signal, () => void close().finally(() => process.exit(0)));
try {
  await cp(sourceRoot, root, {
    recursive: true,
    filter: path => !path.slice(sourceRoot.length).split("/").some(part =>
      [".git", "node_modules", ".next", "test-results", "playwright-report", "target", ".cache", ".aws", ".codex", ".agents"].includes(part) || part === ".env" || part.startsWith(".env.")),
  });
  for (const relative of ["node_modules", "apps/web/node_modules", "packages/types/node_modules", "packages/tx/node_modules", "packages/api/node_modules"]) {
    try { await access(resolve(sourceRoot, relative)); } catch { continue; }
    await symlink(resolve(sourceRoot, relative), resolve(root, relative), "dir");
  }
  const web = resolve(root, "apps/web");
  await rename(resolve(web, "src/components/wallet-session.tsx"), resolve(web, "src/components/wallet-session.original.tsx"));
  await writeFile(resolve(web, "src/components/wallet-session.tsx"), `"use client";
import { useEffect, useState, type ReactNode } from "react";
import { MockWalletSession, type WalletSession } from "./wallet-session.original";
export * from "./wallet-session.original";
type Fixture = { address: string | null; networkId: 0 | 1; heldUnits?: string[] };
const refuse: WalletSession["submitIntent"] = async intent => {
  const state = window as unknown as { __venueQAAttempts: unknown[] };
  state.__venueQAAttempts.push({ kind: "submit", intent });
  throw new Error("Private UI QA cannot sign or submit transactions.");
};
export function WalletSessionProvider({ children }: { children: ReactNode; restoreWallet?: boolean }) {
  const [fixture, setFixture] = useState<Fixture>({ address: null, networkId: 1 });
  useEffect(() => {
    const state = window as unknown as { __venueQAAttempts: unknown[] };
    state.__venueQAAttempts = [];
    setFixture(JSON.parse(localStorage.getItem("aggro_venue_qa_wallet") ?? '{"address":null,"networkId":1}'));
    document.documentElement.dataset.venueQaReady = "true";
  }, []);
  return <MockWalletSession address={fixture.address} addresses={fixture.address ? [fixture.address] : []} chain={fixture.address ? "cardano" : null} networkId={fixture.networkId} heldUnits={fixture.heldUnits} submitIntent={refuse}>{children}</MockWalletSession>;
}
`);
  await cp(resolve(web, "e2e/fixtures/mock-trading.tsx"), resolve(web, "src/components/trading-status.tsx"));
  process.env.NEXT_PUBLIC_NETWORK = "mainnet";
  process.env.NEXT_PUBLIC_API_URL = `http://127.0.0.1:${apiPort}`;
  // Keep workspace package source inside this snapshot. Shared dependencies
  // must not send hot updates from concurrent changes in the original checkout.
  const aliases = {};
  for (const name of ["api", "types", "tx"]) {
    const directory = resolve(root, "packages", name);
    const metadata = JSON.parse(await readFile(resolve(directory, "package.json"), "utf8"));
    for (const [entry, target] of Object.entries(metadata.exports)) {
      if (typeof target === "string") aliases[`@aggro/${name}${entry === "." ? "" : entry.slice(1)}$`] = resolve(directory, target);
    }
  }
  const { default: originalConfig } = await import(pathToFileURL(resolve(web, "next.config.ts")).href);
  const require = createRequire(resolve(web, "package.json"));
  app = require("next")({ dev: true, webpack: true, dir: web, hostname: "127.0.0.1", port: webPort, conf: { ...originalConfig, webpack(config, options) { const prepared = originalConfig.webpack ? originalConfig.webpack(config, options) : config; prepared.resolve.alias = { ...prepared.resolve.alias, ...aliases }; return prepared; } } });
  await app.prepare();
  const handle = app.getRequestHandler();
  server = http.createServer((req, res) => handle(req, res));
  await new Promise((resolve, reject) => {
    server.once("error", reject);
    server.listen(webPort, "127.0.0.1", resolve);
  });
  console.log(`Private venue QA snapshot ${root}; http://127.0.0.1:${webPort}; wallet signing and submission unavailable.`);
} catch (error) {
  console.error(error);
  await close();
  process.exitCode = 1;
}
