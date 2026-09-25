import { readFileSync } from "node:fs";

const lock = readFileSync(new URL("../pnpm-lock.yaml", import.meta.url), "utf8");
const banned = ["@meshsdk", "mesh-sdk", "whisky-evaluator", "@meshsdk/core-csl"];
const hit = banned.find((p) => lock.includes(p));
if (hit) {
  console.error(`Forbidden Mesh/WASM package in lockfile: ${hit}`);
  process.exit(1);
}
console.log("lockfile: no Mesh packages");
