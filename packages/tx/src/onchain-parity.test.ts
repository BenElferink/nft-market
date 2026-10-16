import { readFileSync } from "node:fs";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { BULK_TX_SERVICE_FEE, TX_SERVICE_FEE } from "@aggro/types";
import { aggroServiceFee, royaltyAmount, sellerProceeds } from "./fees.ts";

const feesAk = readFileSync(
  path.join(process.cwd(), "packages/contracts/lib/aggro/fees.ak"),
  "utf8",
);

const ADA = 1_000_000n;

describe("TypeScript fees stay locked to the Aiken validator", () => {
  it("shares the 2 ADA on-chain service minimum", () => {
    expect(feesAk).toMatch(/pub const lovelace_per_ada: Int = 1_000_000/);
    expect(feesAk).toMatch(/pub const tx_service_fee: Int = 2_000_000/);
    expect(feesAk).not.toMatch(/percent_fee/);
    expect(TX_SERVICE_FEE).toBe(5n * ADA);
    expect(BULK_TX_SERVICE_FEE).toBe(25n * ADA);
    expect(aggroServiceFee(1)).toBe(TX_SERVICE_FEE);
    expect(aggroServiceFee(2)).toBe(BULK_TX_SERVICE_FEE);
  });

  it("sale_service is the 2 ADA minimum; bulk may pay more off-chain", () => {
    expect(feesAk).toMatch(/pub fn sale_service\(\) -> Int/);
    expect(feesAk).toMatch(/price - royalty_amount\(price, royalty_bps\)/);
    expect(feesAk).not.toContain("Seller 1% tax");
  });

  it("allows 0 bps as a valid sale (no royalty output)", () => {
    expect(feesAk).toMatch(/sale_ok_allows_zero_or_missing_royalty/);
    expect(feesAk).toMatch(/sale_ok\(88_000_000, 0\)/);
    expect(royaltyAmount(88n * ADA, 0n)).toBe(0n);
    expect(sellerProceeds(88n * ADA, 0n)).toBe(88n * ADA);
  });

  it("matches the compiled examples the Aiken tests pin", () => {
    const table = [
      { price: 50n * ADA, bps: 0n, royalty: 0n, seller: 50n * ADA },
      { price: 88n * ADA, bps: 500n, royalty: 4_400_000n, seller: 83_600_000n },
      { price: 100n * ADA, bps: 0n, royalty: 0n, seller: 100n * ADA },
      { price: 200n * ADA, bps: 0n, royalty: 0n, seller: 200n * ADA },
      { price: 200n * ADA, bps: 500n, royalty: 10n * ADA, seller: 190n * ADA },
      { price: 100n * ADA, bps: 500n, royalty: 5n * ADA, seller: 95n * ADA },
    ];
    for (const row of table) {
      expect(royaltyAmount(row.price, row.bps)).toBe(row.royalty);
      expect(sellerProceeds(row.price, row.bps)).toBe(row.seller);
      expect(row.seller + row.royalty).toBe(row.price);
    }
  });
});

describe("Bid validator stays locked to asset and collection kinds", () => {
  const bidAk = readFileSync(
    path.join(process.cwd(), "packages/contracts/lib/aggro/bids.ak"),
    "utf8",
  );
  const validator = readFileSync(
    path.join(process.cwd(), "packages/contracts/validators/bid.ak"),
    "utf8",
  );

  it("pins BidKind Asset vs Collection and owner-authorized reject/accept", () => {
    expect(bidAk).toMatch(/pub type BidKind/);
    expect(bidAk).toMatch(/Asset \{ policy_id: PolicyId, asset_name: ByteArray \}/);
    expect(bidAk).toMatch(/Collection \{ policy_id: PolicyId \}/);
    expect(bidAk).toMatch(/reject_ok\(/);
    expect(bidAk).toMatch(/is_asset_kind\(kind\) && owner_signed && service_paid && refunded/);
    expect(bidAk).toMatch(/input_lovelace == amount && service_paid && nft_to_offeror && owner_paid && owner_signed/);
    expect(bidAk).toMatch(/value_holds_kind/);
    expect(bidAk).toMatch(/assets.has_nft/);
    expect(bidAk).toMatch(/assets.has_any_nft/);
    expect(validator).toMatch(/use aggro\/bids/);
    expect(validator).toMatch(/authorized_nft\(self, kind, ask_hash\)/);
    expect(validator).toMatch(/royalty.registry_for/);
    expect(validator).toMatch(/settlement.paid_with_tag/);
    expect(validator).toMatch(/settlement.Owner/);
    expect(validator).toMatch(/settlement.nft_with_tag/);
    expect(validator).toMatch(/settlement.refunded_in_full/);
    expect(validator).toMatch(/without_lovelace\(spent.output.value\)/);
  });
});

describe("Ask quantity classification stays locked to Aiken", () => {
  const assetsAk = readFileSync(
    path.join(process.cwd(), "packages/contracts/lib/aggro/assets.ak"),
    "utf8",
  );
  const askAk = readFileSync(
    path.join(process.cwd(), "packages/contracts/validators/ask.ak"),
    "utf8",
  );

  it("pins NFT qty 1, token >1, burned 0, and ask spend checks live quantity", () => {
    expect(assetsAk).toMatch(/pub fn is_nft\(quantity: Int\)/);
    expect(assetsAk).toMatch(/quantity == 1/);
    expect(assetsAk).toMatch(/pub fn is_token\(quantity: Int\)/);
    expect(assetsAk).toMatch(/quantity > 1/);
    expect(assetsAk).toMatch(/pub fn is_burned\(quantity: Int\)/);
    expect(assetsAk).toMatch(/ask_qty_ok/);
    expect(assetsAk).toMatch(/bid_fill_qty_ok/);
    expect(askAk).toMatch(/royalty.registry_for/);
    expect(askAk).toMatch(/settlement.sale_with_tags/);
    expect(askAk).toMatch(/seller_gets \+ deposit/);
    expect(askAk).toMatch(/fees.service_authorized/);
    expect(askAk).toMatch(/aggro_assets.ask_qty_ok\(qty\)/);
    expect(askAk).toMatch(/assets.quantity_of\(spent.output.value, policy_id, asset_name\)/);
  });
});
