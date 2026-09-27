import { afterEach, describe, expect, it } from "vitest";
import { kupoConfig, marketWatchAddresses } from "./config.ts";
import {
  amountFromKupoValue,
  kupoMatchesQuery,
  matchToBfUtxo,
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
