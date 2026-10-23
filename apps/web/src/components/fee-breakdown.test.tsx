import { afterEach, describe, expect, it } from "vitest";
import { cleanup, render, screen, within } from "@testing-library/react";
import { breakdownLines, FeeBreakdown } from "./fee-breakdown";
import { AdaUsdProvider } from "./ada-usd";
import {
  acceptOfferIntent,
  buyIntent,
  cancelOfferIntent,
  listIntent,
  migrateIntent,
  offerIntent,
  payoutSum,
  rejectOfferIntent,
  unlistIntent,
  updatePriceIntent,
} from "@aggro/tx";
import { BULK_TX_SERVICE_FEE, TX_SERVICE_FEE } from "@aggro/types";
import type { Listing, Offer, TxIntent } from "@aggro/types";

afterEach(cleanup);

it("deducts actual source ADA rather than a normalized refund from foreign buy funding", () => {
  const terms = { payouts: [], sellerLovelace: "50000000", royaltyLovelace: "0", venueFeeLovelace: "1000000", depositLovelace: "1000000", escrowLovelace: "800000", nftDepositLovelace: "2000000" };
  const listing: Listing = { ...aggro, venue: "jpg-v3", marketTerms: terms };
  const intent: TxIntent = { kind: "buy", venue: "jpg-v3", description: "Buy", aggroService: true, notes: [], build: { action: "buy", listings: [listing] }, payouts: [
    { address: "seller", lovelace: "50000000", label: "Seller" },
    { address: "fee", lovelace: "1000000", label: "Venue fee" },
    { address: "seller", lovelace: "1000000", label: "Source escrow returned to owner" },
    { address: "buyer", lovelace: "2000000", label: "ADA with your NFT" },
    { address: "aggro", lovelace: "5000000", label: "Aggro service fee" },
  ] };
  expect(breakdownLines(intent).total).toBe(58_200_000n);
});

it("keeps foreign offer escrow out of the accepting wallet's additional funding", () => {
  const offer: Offer = { id: "external", venue: "jamonbread", utxo: { txHash: "cc", index: 0 }, kind: "collection", policyId: "aa".repeat(28), offeror: "offeror", amountLovelace: "100000000", marketTerms: { payouts: [], sellerLovelace: "97500000", royaltyLovelace: "0", venueFeeLovelace: "2500000", depositLovelace: "2000000", escrowLovelace: "102000000", nftDepositLovelace: "3000000" } };
  const intent: TxIntent = { kind: "accept-offer", venue: offer.venue, description: "Accept", aggroService: false, notes: [], build: { action: "accept-offer", offer }, payouts: [
    { address: "seller", label: "Seller", lovelace: "97500000", side: "credit" },
    { address: "treasury", label: "Venue fee", lovelace: "2500000", side: "info" },
    { address: "offeror", label: "ADA with the offeror's NFT", lovelace: "3000000", side: "info" },
    { address: "", label: "Additional output funding", lovelace: "1000000" },
  ] };
  const result = breakdownLines(intent, "200000");
  expect(result.total).toBe(1_200_000n);
  expect(result.received).toBe(97_500_000n);
});

it("keeps same-recipient mixed order amounts and source funding separate", () => {
  const terms = (seller: string, royalty: string, venueFee: string, deposit: string, escrow: string) => ({ payouts: [{ address: "same-seller", label: "Seller", lovelace: seller }, { address: "same-seller", label: "Collection royalties", lovelace: royalty }, { address: "same-seller", label: "Venue fee", lovelace: venueFee }, { address: "same-seller", label: "Source escrow returned to owner", lovelace: deposit }, { address: "buyer", label: "ADA with your NFT", lovelace: "2000000" }], sellerLovelace: seller, royaltyLovelace: royalty, venueFeeLovelace: venueFee, depositLovelace: deposit, escrowLovelace: escrow, nftDepositLovelace: "2000000" });
  const first: Listing = { ...aggro, name: "First source", utxo: { txHash: "first", index: 0 }, priceLovelace: "88000000", marketTerms: terms("83600000", "4400000", "0", "3000000", "3000000") };
  const second: Listing = { ...aggro, name: "Second source", venue: "jpg-v3", utxo: { txHash: "second", index: 1 }, priceLovelace: "55000000", marketTerms: terms("50000000", "2000000", "3000000", "2000000", "1000000") };
  const intent: TxIntent = { kind: "buy", venue: "aggro", description: "Buy mixed sources", aggroService: true, notes: [], build: { action: "buy", listings: [first, second] }, payouts: [...first.marketTerms!.payouts, ...second.marketTerms!.payouts, { address: "aggro", label: "Aggro service fee", lovelace: "25000000" }] };
  render(<FeeBreakdown intent={intent} collapsible={false} combine />);
  const groups = screen.getAllByTestId("order-review");
  expect(groups).toHaveLength(2);
  expect(groups[0]).toHaveAttribute("data-source", "first#0");
  expect(groups[1]).toHaveAttribute("data-source", "second#1");
  expect(groups[0]).toHaveTextContent("Seller₳83.6");
  expect(groups[0]).toHaveTextContent("Collection royalties₳4.4");
  expect(groups[1]).toHaveTextContent("Seller₳50");
  expect(groups[1]).toHaveTextContent("Venue fee₳3");
  expect(groups[1]).toHaveTextContent("Source escrow returned to owner₳2");
  expect(groups[1]).toHaveTextContent("ADA already locked in this source₳1");
  expect(screen.getByTestId("tx-breakdown-total")).toHaveTextContent("₳173");
  expect(screen.getAllByText("Aggro service fee")).toHaveLength(1);
});

it("shows every mixed unlist refund and keeps asks informational with one service fee", () => {
  const first: Listing = { ...aggro, name: "Aggro refund", utxo: { txHash: "first", index: 0 }, marketTerms: { payouts: [], sellerLovelace: "0", royaltyLovelace: "0", venueFeeLovelace: "0", depositLovelace: "3000000", escrowLovelace: "3000000", nftDepositLovelace: "0" } };
  const second: Listing = { ...first, venue: "wayup", name: "Wayup refund", utxo: { txHash: "second", index: 1 }, marketTerms: { ...first.marketTerms!, depositLovelace: "2000000", escrowLovelace: "1000000" } };
  const intent: TxIntent = { kind: "unlist", venue: "aggro", description: "Unlist selected sources", aggroService: true, notes: [], build: { action: "unlist", listings: [first, second] }, payouts: [{ address: "owner", label: "Returned to you", lovelace: "3000000", side: "info" }, { address: "owner", label: "Returned to you", lovelace: "2000000", side: "info" }, { address: "owner", label: "Ask", lovelace: first.priceLovelace, side: "info" }, { address: "owner", label: "Ask", lovelace: second.priceLovelace, side: "info" }, { address: "", label: "Additional output funding", lovelace: "1000000" }, { address: "aggro", label: "Aggro service fee", lovelace: "25000000" }] };
  render(<FeeBreakdown intent={intent} collapsible={false} />);
  const groups = screen.getAllByTestId("order-review");
  expect(groups[0]).toHaveTextContent("Returned to you₳3");
  expect(groups[1]).toHaveTextContent("Returned to you₳2");
  expect(groups[1]).toHaveTextContent("Additional output funding₳1");
  expect(screen.getByTestId("tx-breakdown-total")).toHaveTextContent("₳26");
  expect(screen.queryByTestId("tx-breakdown-receive")).not.toBeInTheDocument();
  expect(screen.getAllByText("Aggro service fee")).toHaveLength(1);
});

const aggro: Listing = {
  id: "a",
  venue: "aggro",
  utxo: { txHash: "bb", index: 0 },
  asset: { quantity: "1",
    policyId: "p".repeat(56),
    assetName: "02",
    unit: `${"p".repeat(56)}02`,
  },
  name: "Ask",
  image: "",
  priceLovelace: "200000000",
  seller: "addr_seller",
  collectionPolicyId: "p".repeat(56),
};

describe("FeeBreakdown", () => {
  it("shows the 5 ADA service fee and no seller tax on Aggro buys", () => {
    const intent = buyIntent([aggro], 0n, "addr_royalty");
    render(<FeeBreakdown intent={intent} />);
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("Aggro service fee");
    expect(screen.getByTestId("fee-breakdown")).not.toHaveTextContent("Seller 1% tax");
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("Transaction breakdown");
    expect(screen.getByTestId("tx-breakdown-total")).toHaveTextContent("₳207");
    expect(screen.getByText("₳200")).toBeInTheDocument();
    expect(screen.getByText("Aggro service fee").closest("li")).toHaveClass("text-muted");
    expect(screen.getByText("Seller").closest("li")).toHaveClass("text-muted");
    expect(breakdownLines(intent).rows.map((row) => row.label)).toEqual([
      "Seller",
      "Aggro service fee",
      "ADA with your NFT",
    ]);
    expect(screen.getByTestId("tx-breakdown-total")).not.toHaveClass("text-muted");
    expect(screen.getByTestId("fee-breakdown")).not.toHaveTextContent("sale service");
    expect(screen.getByTestId("fee-breakdown").textContent?.match(/Aggro service fee/g)?.length).toBe(1);
  });

  it("shows USD next to the checkout total", () => {
    const intent = buyIntent([aggro], 0n, "addr_royalty");
    render(
      <AdaUsdProvider initialUsdPerAda={0.5}>
        <FeeBreakdown intent={intent} collapsible={false} />
      </AdaUsdProvider>,
    );
    const total = screen.getByTestId("tx-breakdown-total");
    expect(total).toHaveTextContent("₳207");
    expect(within(total).getByTestId("usd-hint")).toHaveTextContent("($103.50)");
    expect(screen.getByText("Seller").closest("li")?.querySelector("[data-testid=usd-hint]")).toBeNull();
  });

  it("hides royalties when they are omitted or zero", () => {
    for (const intent of [buyIntent([aggro]), buyIntent([aggro], 0n, "addr_royalty")]) {
      const preview = breakdownLines(intent);
      expect(preview.rows.map((row) => row.label)).not.toContain("Collection royalties");
      expect(preview.total).toBe(207_000_000n);
    }
  });

  it("labels policy royalty fees instead of the owner address", () => {
    const intent = buyIntent(
      [aggro],
      500n,
      "addr_royalty_owner_should_not_appear",
    );
    render(<FeeBreakdown intent={intent} />);
    const preview = screen.getByTestId("fee-breakdown");
    expect(preview).toHaveTextContent("Collection royalties");
    expect(preview).not.toHaveTextContent("addr_royalty_owner_should_not_appear");
    expect(breakdownLines(intent).rows.map((row) => row.label)).toEqual([
      "Seller",
      "Collection royalties",
      "Aggro service fee",
      "ADA with your NFT",
    ]);
  });

  it("shows the sale split, service fee and NFT deposit on accept-offer", () => {
    const offer: Offer = {
      id: "o",
      venue: "aggro",
      chain: "cardano",
      utxo: { txHash: "cc", index: 0 },
      kind: "asset",
      policyId: "p".repeat(56),
      assetName: "01",
      amountLovelace: "50000000",
      offeror: "addr_offeror",
    };
    const intent = acceptOfferIntent(offer, {
      sellerAddress: "addr_seller",
      royalty: { bps: 500n, address: "addr_royalty" },
    });
    const preview = breakdownLines(intent);
    expect(preview.rows.map((row) => row.label)).toEqual([
      "Seller",
      "Collection royalties",
      "ADA with the offeror's NFT",
      "Aggro service fee",
    ]);
    expect(preview.total).toBe(TX_SERVICE_FEE+2_000_000n);
    expect(preview.received).toBe(47_500_000n);
    render(<FeeBreakdown intent={intent} collapsible={false} />);
    expect(screen.getByTestId("tx-breakdown-receive")).toHaveTextContent("₳47.5");
    expect(screen.getByTestId("tx-breakdown-total")).toHaveTextContent("₳7");
  });
});

describe("breakdown conservation", () => {
  it("totals match on-chain payouts with no double-counted tax", () => {
    const cases = [
      buyIntent([aggro], 0n, "addr_royalty"),
      buyIntent([aggro], 500n, "addr_royalty"),
      buyIntent(
        [aggro, { ...aggro, id: "b", name: "Delta", priceLovelace: "126000000" }],
        500n,
        "addr_royalty",
      ),
    ];
    for (const intent of cases) {
      const preview = breakdownLines(intent);
      expect(preview.total).toBe(payoutSum(intent.payouts));
      expect(preview.rows.filter((row) => row.label === "Seller 1% tax")).toHaveLength(0);
      expect(preview.rows.filter((row) => row.label === "Aggro service fee")).toHaveLength(1);
      expect(preview.rows.some((row) => row.label.includes("Aggro 1%"))).toBe(false);
    }
  });

  it("places royalties under Seller and before the service fee", () => {
    const intent = buyIntent([aggro], 500n, "addr_royalty");
    expect(breakdownLines(intent).rows.map((row) => row.label)).toEqual([
      "Seller",
      "Collection royalties",
      "Aggro service fee",
      "ADA with your NFT",
    ]);
    expect(breakdownLines(intent).total).toBe(207_000_000n);
  });

  it("adds a known network fee on top of the listing settlement", () => {
    const intent = buyIntent([aggro], 0n, "addr_royalty");
    const preview = breakdownLines(intent, "250000");
    expect(preview.networkPending).toBe(false);
    expect(preview.total).toBe(payoutSum(intent.payouts) + 250_000n);
    expect(preview.rows.at(-1)).toEqual({ label: "Network fee", value: "₳0.25", side: "debit" });
  });

  it("Alpha 88 ADA / 5% royalty matches the live buy drawer", () => {
    const alpha = { ...aggro, name: "Alpha", priceLovelace: "88000000" };
    const preview = breakdownLines(buyIntent([alpha], 500n, "addr_hero"));
    expect(preview.rows).toEqual([
      { label: "Seller", value: "₳83.6", side: "debit" },
      { label: "Collection royalties", value: "₳4.4", side: "debit" },
      { label: "Aggro service fee", value: "₳5", side: "debit" },
      { label: "ADA with your NFT", value: "₳2", side: "debit" },
    ]);
    expect(preview.total).toBe(95_000_000n);
  });

  it("combines seller and royalty rows for a cart-style preview", () => {
    const intent = buyIntent(
      [
        { ...aggro, priceLovelace: "88000000" },
        { ...aggro, id: "r", venue: "aggro", priceLovelace: "55000000", collectionPolicyId: "b".repeat(56) },
      ],
      (item) =>
        item.collectionPolicyId === aggro.collectionPolicyId
          ? { bps: 500n, address: "addr_hero" }
          : { bps: 200n, address: "addr_relic" },
    );
    const preview = breakdownLines(intent, undefined, { combine: true });
    expect(preview.rows).toEqual([
      { label: "Sellers", value: "₳137.5", side: "debit" },
      { label: "Collections royalties", value: "₳5.5", side: "debit" },
      { label: "Aggro service fee", value: "₳25", side: "debit" },
      { label: "ADA with your NFT", value: "₳4", side: "debit" },
    ]);
    expect(preview.total).toBe(payoutSum(intent.payouts));
    expect(preview.total).toBe(172_000_000n);
  });

  it("charges 25 ADA once for two Aggro listings", () => {
    const intent = buyIntent(
      [aggro, { ...aggro, id: "c", priceLovelace: "100000000" }],
      0n,
      "addr_royalty",
    );
    const service = breakdownLines(intent).rows.filter((row) => row.label === "Aggro service fee");
    expect(service).toEqual([{ label: "Aggro service fee", value: "₳25", side: "debit" }]);
    expect(breakdownLines(intent).total).toBe(payoutSum(intent.payouts));
    expect(payoutSum(intent.payouts)).toBe(304_000_000n + BULK_TX_SERVICE_FEE);
  });

  it("list intents show the ask as info and charge 5 ADA for one asset and 25 ADA for bulk", () => {
    const single = listIntent([{ priceLovelace: "88000000", name: "Alpha" }]);
    expect(breakdownLines(single).rows.map((row) => row.label)).toEqual(["Ask", "Aggro service fee"]);
    expect(breakdownLines(single).total).toBe(TX_SERVICE_FEE);
    expect(breakdownLines(single).rows[0]).toEqual({ label: "Ask", value: "₳88", side: "info" });
    const bulk = listIntent([
      { priceLovelace: "88000000", name: "Alpha" },
      { priceLovelace: "100000000", name: "Bravo" },
    ]);
    expect(breakdownLines(bulk).total).toBe(BULK_TX_SERVICE_FEE);
  });

  it("place-offer shows seller, royalties, and service in the debit total", () => {
    const intent = offerIntent("10000000", { kind: "asset", policyId: "p".repeat(56), assetName: "01" }, {
      sellerAddress: "addr_seller",
      royalty: { bps: 500n, address: "addr_royalty" },
    });
    const preview = breakdownLines(intent);
    expect(preview.rows).toEqual([
      { label: "Seller", value: "₳9.5", side: "debit" },
      { label: "Collection royalties", value: "₳0.5", side: "debit" },
      { label: "Aggro service fee", value: "₳5", side: "debit" },
    ]);
    expect(preview.total).toBe(15_000_000n);
    expect(preview.received).toBe(0n);
  });

  it("cancel and reject show the refund as info plus the 5 ADA service fee", () => {
    const offer: Offer = {
      id: "o",
      venue: "aggro",
      chain: "cardano",
      utxo: { txHash: "cc", index: 0 },
      kind: "asset",
      policyId: "p".repeat(56),
      assetName: "01",
      amountLovelace: "70000000",
      offeror: "addr_offeror",
    };
    const cancel = breakdownLines(cancelOfferIntent(offer));
    expect(cancel.rows.map((row) => row.label)).toEqual(["Returned to you", "Aggro service fee"]);
    expect(cancel.total).toBe(TX_SERVICE_FEE);
    const reject = breakdownLines(rejectOfferIntent(offer));
    expect(reject.rows.map((row) => row.label)).toEqual(["Returned to offeror", "Aggro service fee"]);
    expect(reject.total).toBe(TX_SERVICE_FEE);
  });

  it("unlist, update-price, and migrate keep the ask off the total", () => {
    const unlist = breakdownLines(unlistIntent([aggro]));
    expect(unlist.rows.map((row) => row.label)).toEqual(["Ask", "Aggro service fee"]);
    expect(unlist.total).toBe(TX_SERVICE_FEE);
    const update = breakdownLines(updatePriceIntent(aggro, "88000000"));
    expect(update.rows[0]).toEqual({ label: "New ask", value: "₳88", side: "info" });
    expect(update.total).toBe(TX_SERVICE_FEE);
    expect(() => migrateIntent({ ...aggro, venue: "cnftio" })).toThrow(/awaiting verification/);
  });

  it("does not show contract notes in the checkout breakdown", () => {
    const foreign = { ...aggro, venue: "aggro" as const };
    const intent = buyIntent(
      [
        { ...foreign, id: "1", seller: "s1" },
        { ...foreign, id: "2", seller: "s2" },
      ],
      500n,
      "addr_royalty",
    );
    render(<FeeBreakdown intent={intent} collapsible={false} />);
    expect(screen.getByTestId("fee-breakdown")).not.toHaveTextContent(/third-party contract/i);
    expect(screen.getByTestId("fee-breakdown")).not.toHaveTextContent(/redeemer/i);
  });

  it("formats checkout amounts with the intent chain symbol", () => {
    const intent = buyIntent([{ ...aggro, chain: "midnight" }], 0n, "addr_royalty");
    expect(breakdownLines(intent).rows.map((row) => row.value)).toEqual(["◆200", "◆5", "◆2"]);
    expect(breakdownLines(buyIntent([{ ...aggro, chain: "midnight" }])).rows[0]?.value).toBe("◆200");
  });
});
