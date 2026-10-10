import { afterEach, describe, expect, it, vi } from "vitest";
import { kupoConfig, marketWatchAddresses } from "./config.ts";
import {
  amountFromKupoValue,
  datumFromKupoBody,
  fetchKupoDatum,
  fetchMatches,
  fetchSpentMatches,
  fetchUnspentMatches,
  kupoAssetKey,
  kupoMatchesQuery,
  kupoSpentSupported,
  kupoTipSlot,
  quoteOversizedIntegers,
  resetKupoSpentSupportCache,
  matchToBfUtxo,
  maxQuantityFromMatches,
  quantityFromMatch,
  tipSlotFromHealth,
  unitFromKupoAssetKey,
} from "./kupo.ts";
import { VENUE_ADDRESSES } from "@aggro/types";

describe("kupo asset keys", () => {
  it("joins policy and asset name on the Kupo dot", () => {
    const policy = "a".repeat(56);
    const name = "deadbeef";
    expect(unitFromKupoAssetKey(`${policy}.${name}`)).toBe(`${policy}${name}`);
    expect(unitFromKupoAssetKey(policy)).toBe(policy);
  });

  it("maps coins and assets onto Blockfrost amount rows", () => {
    const policy = "b".repeat(56);
    const amount = amountFromKupoValue({
      coins: 2_000_000,
      assets: { [`${policy}.01`]: 1 },
    });
    expect(amount).toEqual([
      { unit: "lovelace", quantity: "2000000" },
      { unit: `${policy}01`, quantity: "1" },
    ]);
  });

  it("round-trips unit and Kupo asset keys", () => {
    const policy = "d".repeat(56);
    const unit = `${policy}babydark`;
    expect(kupoAssetKey(unit)).toBe(`${policy}.babydark`);
    expect(unitFromKupoAssetKey(kupoAssetKey(unit))).toBe(unit);
  });

  it("reads quantity from a Kupo match and picks the max across outputs", () => {
    const policy = "e".repeat(56);
    const unit = `${policy}01`;
    const match = {
      transaction_id: "aa",
      output_index: 0,
      address: "addr1",
      value: { coins: 1, assets: { [`${policy}.01`]: 50 } },
    };
    expect(quantityFromMatch(unit, match)).toBe("50");
    expect(
      maxQuantityFromMatches(unit, [
        { ...match, value: { coins: 1, assets: { [`${policy}.01`]: 1 } } },
        match,
      ]),
    ).toBe("50");
  });
});

describe("matchToBfUtxo", () => {
  it("copies tx ref, address, value, and resolved datum", () => {
    const policy = "c".repeat(56);
    const utxo = matchToBfUtxo(
      {
        transaction_id: "aa".repeat(32),
        output_index: 3,
        address: VENUE_ADDRESSES["jpg-v3"],
        value: { coins: "1500000", assets: { [`${policy}.ff`]: 1 } },
        datum_hash: "dd".repeat(32),
        datum_type: "inline",
        datum: "d87980",
      },
      "d87980",
    );
    expect(utxo.tx_hash).toBe("aa".repeat(32));
    expect(utxo.output_index).toBe(3);
    expect(utxo.inline_datum).toBe("d87980");
    expect(utxo.amount.find((row) => row.unit === `${policy}ff`)?.quantity).toBe("1");
  });
});

describe("kupoMatchesQuery", () => {
  it("uses Kupo flag-style query params", () => {
    expect(
      kupoMatchesQuery({
        unspent: true,
        resolveHashes: true,
        createdAfter: 10,
        createdBefore: 20,
      }),
    ).toBe("unspent&resolve_hashes&created_after=10&created_before=20");
  });

  it("omits created_after=0 so Demeter does not 400 the slot range", () => {
    expect(kupoMatchesQuery({ unspent: true, createdAfter: 0, createdBefore: 30_000_000 })).toBe(
      "unspent&created_before=30000000",
    );
  });
});

describe("kupoConfig", () => {
  const prevUrl = process.env.KUPO_URL;
  const prevKey = process.env.KUPO_API_KEY;

  afterEach(() => {
    if (prevUrl === undefined) delete process.env.KUPO_URL;
    else process.env.KUPO_URL = prevUrl;
    if (prevKey === undefined) delete process.env.KUPO_API_KEY;
    else process.env.KUPO_API_KEY = prevKey;
  });

  it("is unset without KUPO_URL", () => {
    delete process.env.KUPO_URL;
    expect(kupoConfig({})).toBeNull();
  });

  it("strips a trailing slash and keeps the Demeter key", () => {
    expect(
      kupoConfig({
        KUPO_URL: "https://mainnet.kupo-v1.demeter.run/",
        KUPO_API_KEY: "dmtr_kupo_test",
      }),
    ).toEqual({
      baseUrl: "https://mainnet.kupo-v1.demeter.run",
      apiKey: "dmtr_kupo_test",
    });
  });
});

describe("marketWatchAddresses", () => {
  it("includes JPG Store without a Blockfrost project id", () => {
    const watched = marketWatchAddresses();
    expect(watched).toContain(VENUE_ADDRESSES["jpg-v3"]);
  });
});

describe("Demeter Kupo responses", () => {
  const cfg = { baseUrl: "https://kupo.example", apiKey: "k" };

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("keeps asset quantities past 2^53 as strings", () => {
    const raw = '{"assets":{"ab.01":12345678901234567890}}';
    const parsed = JSON.parse(quoteOversizedIntegers(raw)) as { assets: Record<string, string> };
    expect(parsed.assets["ab.01"]).toBe("12345678901234567890");
    expect(maxQuantityFromMatches("ab01", [{
      transaction_id: "aa",
      output_index: 0,
      address: "addr",
      value: { coins: 1, assets: { "ab.01": parsed.assets["ab.01"] } },
    }])).toBe("12345678901234567890");
  });

  it("does not treat invalid JSON as an empty unspent set", async () => {
    vi.stubGlobal("fetch", async () => new Response("not-json", { status: 200 }));
    await expect(fetchMatches(cfg, "addr1", { unspent: true })).rejects.toThrow(/invalid JSON/);
  });

  it("does not cache a transient spent-probe failure", async () => {
    resetKupoSpentSupportCache();
    let calls = 0;
    vi.stubGlobal("fetch", async () => {
      calls += 1;
      if (calls === 1) return new Response("nope", { status: 401 });
      return new Response("[]", { status: 200 });
    });
    expect(await kupoSpentSupported(cfg)).toBe(false);
    expect(await kupoSpentSupported(cfg)).toBe(true);
    resetKupoSpentSupportCache();
  });

  it("reads the tip from /health most_recent_checkpoint", async () => {
    expect(tipSlotFromHealth({ most_recent_checkpoint: 198_928_359 })).toBe(198_928_359);
    vi.stubGlobal("fetch", async (input: RequestInfo | URL) => {
      expect(String(input)).toBe("https://kupo.example/health");
      return new Response(
        JSON.stringify({ connection_status: "connected", most_recent_checkpoint: 198_928_359 }),
        { status: 200 },
      );
    });
    expect(await kupoTipSlot(cfg)).toBe(198_928_359);
  });

  it("does not send resolve_hashes for unspent address dumps", async () => {
    const urls: string[] = [];
    vi.stubGlobal("fetch", async (input: RequestInfo | URL) => {
      urls.push(String(input));
      return new Response(
        JSON.stringify([
          {
            transaction_id: "aa",
            output_index: 0,
            address: "addr1",
            value: { coins: 1 },
          },
        ]),
        { status: 200 },
      );
    });
    const matches = await fetchUnspentMatches(cfg, "addr1");
    expect(matches).toHaveLength(1);
    expect(urls.some((url) => url.includes("resolve_hashes"))).toBe(false);
    expect(urls[0]).toContain("/matches/addr1?unspent");
  });

  it("retries resolve_hashes 500 without hashes instead of throwing", async () => {
    const urls: string[] = [];
    vi.stubGlobal("fetch", async (input: RequestInfo | URL) => {
      const url = String(input);
      urls.push(url);
      if (url.includes("resolve_hashes")) return new Response("nope", { status: 500 });
      return new Response(JSON.stringify([]), { status: 200 });
    });
    const page = await fetchMatches(cfg, "addr1", { unspent: true, resolveHashes: true });
    expect(page.matches).toEqual([]);
    expect(urls.some((url) => url.includes("resolve_hashes"))).toBe(true);
    expect(urls.some((url) => url.includes("unspent") && !url.includes("resolve_hashes"))).toBe(true);
  });

  it("retries Kupo 429 then succeeds", async () => {
    let calls = 0;
    vi.stubGlobal("fetch", async () => {
      calls += 1;
      if (calls === 1) return new Response("slow down", { status: 429 });
      return new Response(JSON.stringify([]), { status: 200 });
    });
    const page = await fetchMatches(cfg, "addr1", { unspent: true });
    expect(page.matches).toEqual([]);
    expect(calls).toBe(2);
  });

  it("throws after Kupo 429 retries are exhausted", async () => {
    vi.stubGlobal("fetch", async () => new Response("slow down", { status: 429 }));
    await expect(fetchMatches(cfg, "addr1", { unspent: true })).rejects.toThrow(/429/);
  }, 30_000);

  it("throws when a spent query is rejected", async () => {
    vi.stubGlobal("fetch", async () => new Response(JSON.stringify({ hint: "spent not supported" }), { status: 400 }));
    await expect(fetchSpentMatches(cfg, "addr1")).rejects.toThrow(/400/);
  });

  it("treats JSON null datum bodies as missing", async () => {
    expect(datumFromKupoBody(null)).toBeNull();
    vi.stubGlobal("fetch", async () => new Response("null", { status: 200 }));
    expect(await fetchKupoDatum(cfg, "ab".repeat(32), new Map())).toBeNull();
  });

  it("falls back to Blockfrost when Kupo returns null", async () => {
    const hash = "cd".repeat(32);
    const urls: string[] = [];
    vi.stubGlobal("fetch", async (input: RequestInfo | URL) => {
      const url = String(input);
      urls.push(url);
      if (url.includes("/datums/")) return new Response("null", { status: 200 });
      if (url.includes("/scripts/datum/") && url.endsWith("/cbor")) {
        return new Response(JSON.stringify({ cbor: "d87980" }), { status: 200 });
      }
      return new Response("{}", { status: 404 });
    });
    const bfCfg = { projectId: "mainnetTest", baseUrl: "https://cardano-mainnet.blockfrost.io/api/v0" };
    expect(await fetchKupoDatum(cfg, hash, new Map(), bfCfg)).toBe("d87980");
    expect(urls.some((url) => url.includes("/datums/"))).toBe(true);
    expect(urls.some((url) => url.includes("/scripts/datum/"))).toBe(true);
  });
});
