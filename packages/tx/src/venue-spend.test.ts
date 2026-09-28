import {
  Address,
  Assets,
  Data,
  InlineDatum,
  TransactionHash,
  UTxO,
} from "@evolution-sdk/evolution";
import { describe, expect, it } from "vitest";
import { hexToBytes } from "./hex.ts";
import {
  cnftioRedeemer,
  marketRedeemer,
  parseEscrowListingDatum,
  tokhunRedeemer,
} from "./plutus-data.ts";
import {
  listingFieldsFrom,
  scriptFromBlockfrostCbor,
  venueRedeemer,
  venueSpendConfig,
} from "./venue-spend.ts";

const seller = "aa".repeat(28);
const policy = "bb".repeat(28);
const name = "416c706861";

function listing(venue: "flipr" | "jpg-v3" | "cnftio" | "tokhun" = "flipr") {
  return {
    id: `${venue}:tx#0`,
    venue,
    chain: "cardano" as const,
    utxo: { txHash: "a".repeat(64), index: 0 },
    asset: { policyId: policy, assetName: name, unit: `${policy}${name}` },
    name: "Alpha",
    image: "",
    priceLovelace: "33000000",
    seller: `addr1q${"c".repeat(50)}`,
    collectionPolicyId: policy,
  };
}

function scriptUtxo(datum: Data.Data) {
  return new UTxO.UTxO({
    transactionId: TransactionHash.fromHex("a".repeat(64)),
    index: 0n,
    address: Address.fromBech32(
      "addr1w8cklyxvkfu4k9k9tevcnqsrk5fxc5rvw2fqwxfvjaswrrgzlu9dt",
    ),
    assets: Assets.fromLovelace(2_000_000n),
    datumOption: new InlineDatum.InlineDatum({ data: datum }),
  });
}

describe("venue spend profiles", () => {
  it("maps venues to escrow or payout spend families", () => {
    expect(venueSpendConfig("flipr")).toEqual({ spend: "escrow", redeemer: "market" });
    expect(venueSpendConfig("cnftio")).toEqual({ spend: "escrow", redeemer: "cnftio" });
    expect(venueSpendConfig("tokhun")).toEqual({ spend: "payout", redeemer: "tokhun" });
    expect(venueSpendConfig("jpg-v3")).toEqual({ spend: "payout", redeemer: "market" });
  });

  it("reads Flipr / CNFT.io price from escrow datums at spend time", () => {
    const encoded = new Data.Constr({
      index: 0n,
      fields: [
        hexToBytes(seller),
        33_000_000n,
        hexToBytes(policy),
        hexToBytes(name),
        hexToBytes(seller),
        0n,
      ],
    });
    const utxo = scriptUtxo(encoded);
    const fields = listingFieldsFrom(utxo, listing("flipr"));
    expect(fields.price).toBe(33_000_000n);
    expect(fields.policyId).toBe(policy);
    expect(parseEscrowListingDatum(encoded)?.price).toBe(33_000_000n);
  });

  it("uses market enum redeemers for Flipr and CNFT-specific cancel redeemers", () => {
    expect(venueRedeemer("flipr", "buy")).toEqual(marketRedeemer.buy());
    expect(venueRedeemer("flipr", "cancel")).toEqual(marketRedeemer.cancel());
    expect(venueRedeemer("cnftio", "buy")).toEqual(cnftioRedeemer.buy());
    expect(venueRedeemer("tokhun", "buy")).toEqual(tokhunRedeemer.buy());
  });

  it("wraps Blockfrost script CBOR in the matching Plutus version", () => {
    const v2 = scriptFromBlockfrostCbor("5910f30100003323");
    expect(v2._tag).toBe("PlutusV2");
  });
});
