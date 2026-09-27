import { loadIndexerEnv } from "./load-env.ts";
import { kupoConfig } from "./kupo.ts";

loadIndexerEnv();
const cfg = kupoConfig()!;
const addr = "addr1w89s3lfv7gkugker5llecq6x3k2vjvfnvp4692laeqe6w6s93vj3j";
const headers: Record<string, string> = { Accept: "application/json" };
if (cfg.apiKey) headers["dmtr-api-key"] = cfg.apiKey;

const res = await fetch(`${cfg.baseUrl}/matches/${addr}?unspent`, {
  headers,
  cache: "no-store",
  signal: AbortSignal.timeout(45_000),
});
const matches = (await res.json()) as Array<Record<string, unknown>>;
const sample = matches[0] ?? {};
const withDatum = matches.filter((row) => row.datum).length;
const withHash = matches.filter((row) => row.datum_hash).length;
const inline = matches.filter((row) => row.datum_type === "inline").length;
console.log(
  JSON.stringify({
    status: res.status,
    count: matches.length,
    keys: Object.keys(sample),
    datumType: sample.datum_type,
    hasDatum: Boolean(sample.datum),
    hasHash: Boolean(sample.datum_hash),
    withDatum,
    withHash,
    inline,
  }),
);

const spent = await fetch(`${cfg.baseUrl}/matches/${addr}?spent`, {
  headers,
  cache: "no-store",
  signal: AbortSignal.timeout(20_000),
});
const spentText = await spent.text();
console.log(JSON.stringify({ spentStatus: spent.status, spentBytes: spentText.length, spentHead: spentText.slice(0, 80) }));
