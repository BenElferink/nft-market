import { describe, expect, it } from "vitest";
import { VENUE_ADDRESSES } from "@aggro/types";
import type { RawUtxo } from "@aggro/adapters";
import type { KupoMatch } from "@aggro/indexer";
import { holderFromAddressRows, holderFromUtxos, holderFromWalletMatches, parseAssetUnit } from "./asset-holder";

const owner =
  "addr1q9p9yq4lz834729chxsdwa7utfp5wr754zkn6hltxz42m594guty04nldwlxnhw8xcgd5pndaaqzzu5qzyvnc8tlgdsqtazkyh";
const unit = `${"d".repeat(56)}beef`;

describe("parseAssetUnit", () => {
  it("requires an even hex unit with a 56-character policy", () => {
    expect(parseAssetUnit(unit)?.policy).toBe("d".repeat(56));
    expect(parseAssetUnit("zz")).toBeNull();
    expect(parseAssetUnit("a".repeat(55))).toBeNull();
  });
});

describe("holder lookup", () => {
  it("reads a wallet output and derives the stake key", () => {
    const match: KupoMatch = {
      transaction_id: "aa".repeat(32),
      output_index: 0,
      address: owner,
      value: { coins: 2_000_000, assets: { [`${"d".repeat(56)}.beef`]: 1 } },
    };
    const holder = holderFromWalletMatches(unit, [match]);
    expect(holder?.address).toBe(owner);
    expect(holder?.stakeAddress?.startsWith("stake1")).toBe(true);
  });

  it("ignores a marketplace script and uses the datum seller", () => {
    const utxo: RawUtxo = {
      address: VENUE_ADDRESSES["jpg-v3"],
      txHash: "c".repeat(64),
      index: 1,
      lovelace: "2000000",
      assets: [{ unit, quantity: "1" }],
      datum: {
        owner,
        payouts: [{ amount: "100000000" }],
      },
    };
    expect(holderFromUtxos(unit, [utxo])?.address).toBe(owner);
  });

  it("picks the largest wallet holder from an address list", () => {
    const other =
      "addr1qx46h2at4w46h2at4w46h2at4w46h2at4w46h2at4w46h2a4guty04nldwlxnhw8xcgd5pndaaqzzu5qzyvnc8tlgdsqjhwqll";
    const holder = holderFromAddressRows([
      { address: VENUE_ADDRESSES["jpg-v3"], quantity: "1" },
      { address: other, quantity: "2" },
      { address: owner, quantity: "1" },
    ]);
    expect(holder?.address).toBe(other);
  });
});
