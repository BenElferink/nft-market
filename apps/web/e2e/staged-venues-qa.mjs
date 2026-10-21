// The source copy alone receives this simulated wallet, readiness and page.
// Every API response is intercepted by the spec; no signing connector is mounted.
import { createRequire } from "node:module";
import { resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { rmSync } from "node:fs";
import { access, cp, mkdtemp, readFile, rm, symlink, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import http from "node:http";

if (process.env.NFT_MARKET_PRIVATE_STAGED_BROWSER_QA !== "true") throw new Error("Explicit private staged browser QA opt-in is required.");
const sourceRoot = fileURLToPath(new URL("../../..", import.meta.url));
const apiPort = Number(process.env.PLAYWRIGHT_STAGED_API_PORT ?? 43240);
const webPort = Number(process.env.PLAYWRIGHT_STAGED_WEB_PORT ?? 43241);
if (![apiPort, webPort].every(port => Number.isInteger(port) && port > 1024 && port <= 65535) || apiPort === webPort) throw new Error("Distinct nonprivileged private QA ports are required.");
const root = await mkdtemp(resolve(tmpdir(), "aggro-staged-venues-qa-"));
// Next may exit before async signal cleanup completes; remove only our own copy.
process.once("exit", () => rmSync(root, { recursive: true, force: true }));
let app, server, closing = false;
async function close() {
  if (closing) return;
  closing = true;
  server?.closeAllConnections(); server?.close();
  if (app) await app.close().catch(() => {});
  await rm(root, { recursive: true, force: true });
}
for (const signal of ["SIGTERM", "SIGINT"]) process.once(signal, () => void close().finally(() => process.exit(0)));

try {
  await cp(sourceRoot, root, { recursive: true, filter: path => !path.slice(sourceRoot.length).split("/").some(part => [".git", "node_modules", ".next", "test-results", "playwright-report", "target", ".cache", ".aws", ".codex", ".agents"].includes(part) || part === ".env" || part.startsWith(".env.")) });
  for (const relative of ["node_modules", "apps/web/node_modules", "packages/types/node_modules", "packages/tx/node_modules", "packages/api/node_modules"]) {
    try { await access(resolve(sourceRoot, relative)); } catch { continue; }
    await symlink(resolve(sourceRoot, relative), resolve(root, relative), "dir");
  }
  const web = resolve(root, "apps/web");
  const deployments = JSON.parse(await readFile(resolve(root, "packages/tx/test-fixtures/legacy-deployments.json"), "utf8"));
  const program = deployments.profiles.find(profile => profile.id === "jpg-legacy-buysell").cbor;
  // SDK-produced fixture also used by the independent real proof-helper tests.
  const body = "a500d9010281825820cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc000181825839011111111111111111111111111111111111111111111111111111111177777777777777777777777777777777777777777777777777777777821a002dc6c0a1581caaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa1414101021a00030d40031a000186a00ed9010281581c11111111111111111111111111111111111111111111111111111111";
  const hash = "61a607895fc9b372926204acfdd01c4b44ba51a507de30f182ec928ad7823438";
  const cbor = `84${body}a203d901028159${(program.length / 2).toString(16).padStart(4, "0")}${program}05a182000082d87a80820101f5f6`;
  const output = "825839011111111111111111111111111111111111111111111111111111111177777777777777777777777777777777777777777777777777777777821a002dc6c0a1581caaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa1414101";
  const fixture = { hash, cbor, walletCbor: `82825820${hash}00${output}`, unit: "aa".repeat(28) + "41" };
  await writeFile(resolve(web, "src/components/staged-qa-provider.tsx"), `"use client";
import { useEffect, useState, type ReactNode } from "react";
import { addressFromPaymentStake } from "@aggro/tx/scripts";
import { MockWalletSession, type WalletSession } from "./wallet-session";
import { ToastProvider } from "./toast";
import { CartProvider } from "@/lib/cart";
import { rememberPending } from "@/lib/pending-transaction";
const fixture = ${JSON.stringify(fixture)};
export const qaAddress = addressFromPaymentStake("11".repeat(28), "77".repeat(28), "mainnet");
export const qaUnit = fixture.unit;
const wallet = { changeAddress: qaAddress, addresses: [qaAddress] };
function event(value: unknown) { const key="aggro.staged.qa.events"; const rows=JSON.parse(sessionStorage.getItem(key) ?? "[]"); rows.push(value); sessionStorage.setItem(key, JSON.stringify(rows)); }
const submit: WalletSession["submitIntent"] = async (intent, observer) => {
  const kind = intent.build?.action === "list" ? "listing" : "recovery";
  const queueKey = "aggro.staged.qa.results";
  const queue = JSON.parse(sessionStorage.getItem(queueKey) ?? "[]") as string[];
  const outcome = queue.shift(); sessionStorage.setItem(queueKey, JSON.stringify(queue));
  if (!outcome) throw new Error("Private QA signature results must be queued explicitly.");
  const signed = { intent, cbor: kind === "recovery" ? fixture.cbor : "00", hash: kind === "recovery" ? fixture.hash : "ee".repeat(32), wallet };
  await observer?.beforeSign?.(signed);
  event({ kind: "mock-wallet-attempt", step: kind, intent });
  if (outcome === "reject") return { status: "error", message: "Mock wallet rejected " + kind + " signature." };
  if (outcome !== "pending") throw new Error("Unknown private QA result.");
  event({ kind: "fake-signature", step: kind, hash: signed.hash, cbor: signed.cbor });
  rememberPending({ kind: "market", wallet: qaAddress, hash: signed.hash, request: { intent, cbor: signed.cbor, bodyHash: signed.hash, wallet, witnesses: "00" } });
  await observer?.onSigned?.(signed);
  return { status: "pending", hash: signed.hash, message: "Mock signed recovery pending; ledger outcome is unknown." };
};
const refresh: NonNullable<WalletSession["refreshUtxos"]> = async () => { event({kind:"mock-wallet-refresh"}); return sessionStorage.getItem("aggro.staged.qa.wallet-live") === "true" ? [fixture.walletCbor] : []; };
export function StagedQAProvider({ children }: { children: ReactNode }) {
  const [walletState, setWalletState] = useState<{address:string|null;networkId:0|1}>({address:null,networkId:1});
  const [live,setLive]=useState(false);
  useEffect(() => { const load=()=>{ setWalletState(JSON.parse(sessionStorage.getItem("aggro.staged.qa.wallet") ?? JSON.stringify({address:qaAddress,networkId:1}))); setLive(sessionStorage.getItem("aggro.staged.qa.wallet-live")==="true"); document.documentElement.dataset.stagedQaReady="true"; }; load(); window.addEventListener("aggro-staged-qa-change",load); return()=>window.removeEventListener("aggro-staged-qa-change",load); },[]);
  return <ToastProvider><CartProvider><MockWalletSession address={walletState.address} addresses={walletState.address ? [walletState.address] : []} networkId={walletState.networkId} chain={walletState.address ? "cardano" : null} heldUnits={live ? [fixture.unit] : []} submitIntent={submit} refreshUtxos={refresh}>{children}</MockWalletSession></CartProvider></ToastProvider>;
}
`);
  await writeFile(resolve(web, "src/app/layout.tsx"), `import type { ReactNode } from "react";
import { StagedQAProvider } from "@/components/staged-qa-provider";
import "./globals.css";
export default function QALayout({children}:{children:ReactNode}) { return <html lang="en" className="dark"><body className="min-h-screen bg-background text-foreground"><StagedQAProvider>{children}</StagedQAProvider></body></html>; }
`);
  await writeFile(resolve(web, "src/app/page.tsx"), `"use client";
import { useEffect, useState } from "react";
import { VENUE_ADDRESSES, marketProfileById, type Listing } from "@aggro/types";
import { unlistIntent } from "@aggro/tx";
import { cardanoHexToBech32 } from "@aggro/tx/address";
import { AssetMarketControls } from "@/components/asset-market-controls";
import { qaAddress, qaUnit } from "@/components/staged-qa-provider";
const source: Listing = { id:"staged-browser-source", venue:"jpg-v2", chain:"cardano", marketProfile:"jpg-legacy-buysell", marketAddress:VENUE_ADDRESSES["jpg-v2-buysell"], marketOwnerKey:"11".repeat(28), seller:qaAddress, utxo:{txHash:"cc".repeat(32),index:0}, asset:{unit:qaUnit,policyId:qaUnit.slice(0,56),assetName:qaUnit.slice(56),quantity:"1"}, name:"Legacy NFT recovery", image:"", priceLovelace:"42000000", collectionPolicyId:qaUnit.slice(0,56) };
const unsupported: Listing = {...source,id:"unverified-browser-source",venue:"jamonbread",marketProfile:"jab-legacy",marketAddress:cardanoHexToBech32("71" + marketProfileById("jab-legacy")!.paymentHash)!,asset:{...source.asset,unit:qaUnit.slice(0,56)+"42",assetName:"42"},name:"Unverified venue order"};
export default function QAPage() {
  const [unlisted,setUnlisted]=useState(false);
  useEffect(()=>{const load=()=>setUnlisted(sessionStorage.getItem("aggro.staged.qa.unlisted")==="true");load();window.addEventListener("aggro-staged-qa-change",load);return()=>window.removeEventListener("aggro-staged-qa-change",load);},[]);
  const listing = unlisted ? {...source,id:"recovered-wallet-holding",venue:"aggro" as const,marketProfile:undefined,marketAddress:undefined,priceLovelace:"0",seller:""} : source;
  return <main className="mx-auto max-w-4xl space-y-6 p-3 sm:p-6"><h1 className="break-words text-xl font-semibold">Staged recovery browser QA</h1><section className="surface-panel min-w-0 space-y-4 p-3" data-testid="qa-eligible"><h2 className="text-lg">Verified legacy recovery</h2><AssetMarketControls listing={listing} listed={!unlisted} unlist={!unlisted ? unlistIntent([source]) : undefined} preferMigrate /></section><section className="surface-panel min-w-0 space-y-4 p-3" data-testid="qa-unverified"><h2 className="text-lg">Unverified venue order</h2><AssetMarketControls listing={unsupported} listed /></section></main>;
}
`);
  await cp(resolve(web, "e2e/fixtures/mock-trading.tsx"), resolve(web, "src/components/trading-status.tsx"));
  process.env.NEXT_PUBLIC_NETWORK = "mainnet";
  process.env.NEXT_PUBLIC_API_URL = `http://127.0.0.1:${apiPort}`;
  const require = createRequire(resolve(web, "package.json"));
  app = require("next")({ dev: true, webpack: true, dir: web, hostname: "127.0.0.1", port: webPort });
  await app.prepare();
  server = http.createServer((req, res) => app.getRequestHandler()(req, res));
  await new Promise((resolve, reject) => { server.once("error", reject); server.listen(webPort, "127.0.0.1", resolve); });
  console.log(`Private staged QA snapshot ${root}; http://127.0.0.1:${webPort}; simulated signatures only, every API intercepted by tests.`);
} catch (error) { console.error(error); await close(); process.exitCode = 1; }
