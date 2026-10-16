/** Opt-in, sequential media benchmark. Discards bytes; never writes image files. */
import { readFile } from "node:fs/promises";
import { performance } from "node:perf_hooks";

const file = process.argv[2];
if (!file) {
  console.error("Usage: node scripts/benchmark-media.mjs samples.json [repetitions=2]");
  process.exit(1);
}
const samples = JSON.parse(await readFile(file, "utf8"));
const repetitions = Number(process.argv[3] ?? 2);
if (!Array.isArray(samples) || !samples.length || samples.length > 100 || !Number.isInteger(repetitions) || repetitions < 1 || repetitions > 3) throw new Error("Use 1–100 samples and 1–3 repetitions.");
for (const sample of samples) {
  if (!sample || typeof sample.id !== "string" || !/^[a-zA-Z0-9_-]{1,80}$/.test(sample.id)) throw new Error("Each sample needs a short alphanumeric id.");
  for (const [kind, raw] of Object.entries(sample)) {
    if (kind === "id") continue;
    if (!["original", "small", "large"].includes(kind) || typeof raw !== "string") throw new Error("Supported variants: original, small, large.");
    const url = new URL(raw);
    if (url.protocol !== "https:" || url.username || url.password) throw new Error("Use public HTTPS URLs without credentials.");
  }
}
console.log("id,variant,repeat,status,ttfb_ms,total_ms,bytes,cache,delivery,redirected,error");
for (const sample of samples) for (const [kind, url] of Object.entries(sample)) {
  if (kind === "id") continue;
  for (let repeat = 1; repeat <= repetitions; repeat++) {
    const start = performance.now(); let bytes = 0, status = 0, ttfb = 0, cache = "", error = "", delivery = "", redirected = false;
    try {
      const response = await fetch(url, { signal: AbortSignal.timeout(20_000), headers: { accept: "image/webp,image/*;q=0.8", referer: "https://aggro.pro/" } });
      ttfb = performance.now() - start; status = response.status;
      cache = (response.headers.get("x-media-cache") ?? response.headers.get("cf-cache-status") ?? response.headers.get("x-cache") ?? "").replace(/[^a-zA-Z0-9 _-]/g, "");
      redirected = response.redirected;
      delivery = response.headers.get("x-media-delivery") === "optimized" ? "optimized" : kind === "original" ? "original" : response.redirected ? "original-fallback" : "unknown";
      if (response.body) for await (const chunk of response.body) {
        bytes += chunk.length;
        if (bytes > 25 * 1024 * 1024) throw new Error("size-limit");
      }
    } catch (cause) { error = cause?.name === "TimeoutError" ? "timeout" : "request-failed"; }
    console.log([sample.id, kind, repeat, status, Math.round(ttfb), Math.round(performance.now() - start), bytes, cache, delivery, redirected, error].join(","));
  }
}
