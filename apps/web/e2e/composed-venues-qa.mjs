// Only the disposable copy receives a simulated wallet and component QA page.
// The spec intercepts every API request; this harness mounts no signing connector.
import { createRequire } from "node:module";
import { resolve } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { rmSync } from "node:fs";
import { access, cp, mkdtemp, readFile, rm, symlink, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import http from "node:http";

if (process.env.NFT_MARKET_PRIVATE_COMPOSITION_BROWSER_QA !== "true") throw new Error("Explicit private composition browser QA opt-in is required.");
const sourceRoot = fileURLToPath(new URL("../../..", import.meta.url));
const apiPort = Number(process.env.PLAYWRIGHT_COMPOSITION_API_PORT ?? 43260);
const webPort = Number(process.env.PLAYWRIGHT_COMPOSITION_WEB_PORT ?? 43261);
if (![apiPort, webPort].every(port => Number.isInteger(port) && port > 1024 && port <= 65535) || apiPort === webPort) throw new Error("Distinct nonprivileged private QA ports are required.");
const root = await mkdtemp(resolve(tmpdir(), "aggro-composition-qa-"));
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
  await writeFile(resolve(web, "src/lib/composition-qa-fixtures.ts"), `import { VENUE_ADDRESSES, type Listing, type Offer } from "@aggro/types";
import { addressFromPaymentStake } from "@aggro/tx/scripts";
export const owner = addressFromPaymentStake("11".repeat(28), "77".repeat(28), "mainnet");
export const seller = addressFromPaymentStake("22".repeat(28), "88".repeat(28), "mainnet");
export const policy = "aa".repeat(28);
export const hash = "66".repeat(32);
function source(id:string, name:string, venue:Listing["venue"], suffix:string, sellerAddress=seller):Listing { return {id,name,venue,seller:sellerAddress,chain:"cardano",utxo:{txHash:suffix.repeat(64),index:0},asset:{policyId:policy,assetName:"4"+suffix,unit:policy+"4"+suffix,quantity:"1"},image:"",priceLovelace:"10000000",collectionPolicyId:policy}; }
export const aggro = source("qa-aggro", "Aggro purchase", "aggro", "1");
export const jpg = {...source("qa-jpg", "JPG V3 purchase", "jpg-v3", "2"),marketProfile:"jpg-v3-ask",marketAddress:VENUE_ADDRESSES["jpg-v3"]};
export const incompatible = {...source("qa-v2", "JPG V2 separate purchase", "jpg-v2", "3"),marketProfile:"jpg-v2-swap",marketAddress:VENUE_ADDRESSES["jpg-v2"]};
export const listed = {...source("qa-listed", "Owned JPG NFT with a long source name", "jpg-v2", "4",owner),marketProfile:"jpg-v2-swap",marketAddress:VENUE_ADDRESSES["jpg-v2"]};
export const ownAggro = source("qa-own-aggro", "Owned Aggro NFT", "aggro", "5",owner);
export const offer:Offer = {id:"qa-offer",venue:"jpg-v2",chain:"cardano",marketProfile:"jpg-v2-swap",marketAddress:VENUE_ADDRESSES["jpg-v2"],utxo:{txHash:"77".repeat(32),index:1},kind:"asset",policyId:policy,assetName:listed.asset.assetName,amountLovelace:"35000000",offeror:seller};
export const collectionOffer:Offer = {...offer,id:"qa-collection-offer",kind:"collection",assetName:undefined,utxo:{txHash:"88".repeat(32),index:1}};
`);
  await writeFile(resolve(web, "src/components/composition-qa-provider.tsx"), `"use client";
import { useEffect, useState, type ReactNode } from "react";
import { MockWalletSession, type WalletSession } from "./wallet-session";
import { ToastProvider } from "./toast";
import { rememberPending, pendingMessage } from "@/lib/pending-transaction";
import { owner, hash } from "@/lib/composition-qa-fixtures";
type Wallet = {address:string|null;networkId:0|1};
function event(value:unknown) {const key="aggro.composition.qa.events";const rows=JSON.parse(sessionStorage.getItem(key)??"[]");rows.push(value);sessionStorage.setItem(key,JSON.stringify(rows));}
const submit:WalletSession["submitIntent"] = async intent => {
  const key="aggro.composition.qa.results";
  const outcomes=JSON.parse(sessionStorage.getItem(key)??"[]");const outcome=outcomes.shift();sessionStorage.setItem(key,JSON.stringify(outcomes));
  event({kind:"mock-wallet-attempt",outcome,intent});
  if(outcome==="reject")return {status:"error",message:"Mock wallet rejected signature"};
  if(outcome!=="pending")throw new Error("Private QA requires an explicit queued signature outcome.");
  const wallet={changeAddress:owner,addresses:[owner]};
  rememberPending({kind:"market",wallet:owner,hash,request:{intent,cbor:"00",bodyHash:hash,wallet,witnesses:"00"}});
  event({kind:"fake-signature",hash,intent});
  return {status:"pending",hash,message:pendingMessage(hash)};
};
export function CompositionQAProvider({children}:{children:ReactNode}) {
  const [wallet,setWallet]=useState<Wallet>({address:null,networkId:1});
  useEffect(()=>{const load=()=>{setWallet(JSON.parse(sessionStorage.getItem("aggro.composition.qa.wallet")??JSON.stringify({address:owner,networkId:1})));document.documentElement.dataset.compositionQaReady="true";};load();window.addEventListener("aggro-composition-qa-change",load);return()=>window.removeEventListener("aggro-composition-qa-change",load);},[]);
  return <MockWalletSession address={wallet.address} addresses={wallet.address?[wallet.address]:[]} chain={wallet.address?"cardano":null} networkId={wallet.networkId} heldUnits={[]} submitIntent={submit}><ToastProvider>{children}</ToastProvider></MockWalletSession>;
}
`);
  await writeFile(resolve(web, "src/app/layout.tsx"), `import "./globals.css";
import { CompositionQAProvider } from "@/components/composition-qa-provider";
import type {ReactNode} from "react";
export default function QALayout({children}:{children:ReactNode}) {return <html lang="en" className="dark"><body className="min-h-screen bg-background text-foreground"><CompositionQAProvider>{children}</CompositionQAProvider></body></html>;}
`);
  await writeFile(resolve(web, "src/app/page.tsx"), `"use client";
import {CartProvider,CartLink,useCart} from "@/lib/cart";
import {AssetOffers} from "@/components/asset-offers";
import {CollectionDesk} from "@/components/collection-desk";
import {aggro,jpg,incompatible,listed,ownAggro,offer,collectionOffer,policy} from "@/lib/composition-qa-fixtures";
const collection={policyId:policy,chain:"cardano" as const,title:"Composition QA collection",description:"Private QA",logo:"",banner:"",socials:{},royaltyBps:0,ownerAddress:""};
function Content(){const cart=useCart();return <main className="mx-auto min-w-0 max-w-4xl space-y-6 p-3 sm:p-6"><h1 className="break-words text-xl font-semibold">Private composition browser QA</h1><div className="flex flex-wrap gap-3"><button type="button" className="btn-primary px-3 py-2" onClick={()=>{cart.add(aggro);cart.add(jpg);cart.add(incompatible);}}>Add QA purchase sources</button><CartLink/></div><section className="surface-panel min-w-0 p-3" data-testid="qa-asset"><AssetOffers listing={listed} offers={[offer]}/></section><section className="surface-panel min-w-0 p-3" data-testid="qa-collection"><CollectionDesk collection={collection} listings={[listed,ownAggro]} offers={[collectionOffer]} events={[]}/></section></main>;}
export default function QAPage(){return <CartProvider collections={[collection]}><Content/></CartProvider>;}
`);
  await cp(resolve(web, "e2e/fixtures/mock-trading.tsx"), resolve(web, "src/components/trading-status.tsx"));
  process.env.NEXT_PUBLIC_NETWORK = "mainnet";
  process.env.NEXT_PUBLIC_API_URL = `http://127.0.0.1:${apiPort}`;
  // Dependency directories are shared, but workspace source must stay frozen.
  // Resolve every package export into this copy so parallel repo edits cannot
  // inject hot updates into a browser case that is already running.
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
  server = http.createServer((req, res) => app.getRequestHandler()(req, res));
  await new Promise((resolve, reject) => { server.once("error", reject); server.listen(webPort, "127.0.0.1", resolve); });
  console.log(`Private composition QA snapshot ${root}; http://127.0.0.1:${webPort}; simulated signatures only, every API intercepted by tests.`);
} catch (error) { console.error(error); await close(); process.exitCode = 1; }
