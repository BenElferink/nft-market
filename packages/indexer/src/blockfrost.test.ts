import { describe, expect, it } from "vitest";
import { addressFromPaymentStake } from "@aggro/tx/scripts";
import type { Listing } from "@aggro/types";
import { classifySpend, type BfTxUtxos } from "./blockfrost.ts";

const payment = "ab".repeat(28);
const stake = "cd".repeat(28);
const enterprise = addressFromPaymentStake(payment, null, "mainnet");
const base = addressFromPaymentStake(payment, stake, "mainnet");
const other = addressFromPaymentStake("11".repeat(28), null, "mainnet");
const unit = `${"ee".repeat(28)}41`;

function listing(seller: string): Listing {
  return {
    id: "listing-1",
    venue: "aggro",
    utxo: { txHash: "aa".repeat(32), index: 0 },
    asset: { policyId: "ee".repeat(28), assetName: "41", unit },
    name: "Alpha",
    image: "",
    priceLovelace: "1000000",
    seller,
    collectionPolicyId: "ee".repeat(28),
  };
}

function spentTo(address: string): BfTxUtxos {
  return {
    inputs: [],
    outputs: [{ address, amount: [{ unit, quantity: "1" }] }],
  };
}

describe("classifySpend", () => {
  it("treats a same-key payout address as an unlist", () => {
    expect(classifySpend(spentTo(base), new Set(), listing(enterprise))).toBe("unlist");
    expect(classifySpend(spentTo(other), new Set(), listing(enterprise))).toBe("sale");
  });
});
