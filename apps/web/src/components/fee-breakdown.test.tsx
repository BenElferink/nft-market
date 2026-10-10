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
import type { Listing, Offer } from "@aggro/types";

afterEach(cleanup);

const aggro: Listing = {
  id: "a",
  venue: "aggro",
  utxo: { txHash: "bb", index: 0 },
  asset: {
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
  it("shows the 2 ADA service fee and no seller tax on Aggro buys", () => {
    const intent = buyIntent([aggro], 0n, "addr_royalty");
    render(<FeeBreakdown intent={intent} />);
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("Aggro service fee");
    expect(screen.getByTestId("fee-breakdown")).not.toHaveTextContent("Seller 1% tax");
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("Transaction breakdown");
    expect(screen.getByTestId("tx-breakdown-total")).toHaveTextContent("₳202");
    expect(screen.getByText("₳200")).toBeInTheDocument();
    expect(screen.getByText("Aggro service fee").closest("li")).toHaveClass("text-muted");
    expect(screen.getByText("Seller").closest("li")).toHaveClass("text-muted");
    expect(breakdownLines(intent).rows.map((row) => row.label)).toEqual([
      "Seller",
      "Aggro service fee",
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
    expect(total).toHaveTextContent("₳202");
    expect(within(total).getByTestId("usd-hint")).toHaveTextContent("($101.00)");
    expect(screen.getByText("Seller").closest("li")?.querySelector("[data-testid=usd-hint]")).toBeNull();
  });

  it("hides royalties when they are omitted or zero", () => {
    for (const intent of [buyIntent([aggro]), buyIntent([aggro], 0n, "addr_royalty")]) {
      const preview = breakdownLines(intent);
      expect(preview.rows.map((row) => row.label)).not.toContain("Collection royalties");
      expect(preview.total).toBe(202_000_000n);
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
    ]);
  });

  it("shows the sale split you receive and the 2 ADA you pay on accept-offer", () => {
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
      "Aggro service fee",
    ]);
    expect(preview.total).toBe(TX_SERVICE_FEE);
    expect(preview.received).toBe(47_500_000n);
    render(<FeeBreakdown intent={intent} collapsible={false} />);
    expect(screen.getByTestId("tx-breakdown-receive")).toHaveTextContent("₳47.5");
    expect(screen.getByTestId("tx-breakdown-total")).toHaveTextContent("₳2");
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
      buyIntent(
        [{ ...aggro, venue: "cnftio", priceLovelace: "100000000" }],
        500n,
        "addr_royalty",
      ),
      buyIntent(
        [aggro, { ...aggro, id: "escrow", venue: "flipr", priceLovelace: "100000000" }],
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
    ]);
    expect(breakdownLines(intent).total).toBe(202_000_000n);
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
      { label: "Aggro service fee", value: "₳2", side: "debit" },
    ]);
    expect(preview.total).toBe(90_000_000n);
  });

  it("combines seller and royalty rows for a cart-style preview", () => {
    const intent = buyIntent(
      [
        { ...aggro, priceLovelace: "88000000" },
        { ...aggro, id: "r", venue: "cnftio", priceLovelace: "55000000", collectionPolicyId: "b".repeat(56) },
      ],
      (item) =>
        item.collectionPolicyId === aggro.collectionPolicyId
          ? { bps: 500n, address: "addr_hero" }
          : { bps: 200n, address: "addr_relic" },
    );
    const preview = breakdownLines(intent, undefined, { combine: true });
    expect(preview.rows).toEqual([
      { label: "Sellers", value: "₳138.6", side: "debit" },
      { label: "Collections royalties", value: "₳4.4", side: "debit" },
      { label: "Aggro service fee", value: "₳10", side: "debit" },
    ]);
    expect(preview.total).toBe(payoutSum(intent.payouts));
    expect(preview.total).toBe(153_000_000n);
  });

  it("charges 10 ADA once for two Aggro listings", () => {
    const intent = buyIntent(
      [aggro, { ...aggro, id: "c", priceLovelace: "100000000" }],
      0n,
      "addr_royalty",
    );
    const service = breakdownLines(intent).rows.filter((row) => row.label === "Aggro service fee");
    expect(service).toEqual([{ label: "Aggro service fee", value: "₳10", side: "debit" }]);
    expect(breakdownLines(intent).total).toBe(payoutSum(intent.payouts));
    expect(payoutSum(intent.payouts)).toBe(300_000_000n + BULK_TX_SERVICE_FEE);
  });

  it("list intents show the ask as info and charge 2 ADA for one asset and 10 ADA for bulk", () => {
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
      { label: "Aggro service fee", value: "₳2", side: "debit" },
    ]);
    expect(preview.total).toBe(12_000_000n);
    expect(preview.received).toBe(0n);
  });

  it("cancel and reject show the refund as info plus the 2 ADA service fee", () => {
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
    const migrate = breakdownLines(migrateIntent({ ...aggro, venue: "cnftio" }));
    expect(migrate.rows.map((row) => row.label)).toEqual(["Ask", "Aggro service fee"]);
    expect(migrate.total).toBe(TX_SERVICE_FEE);
  });

  it("does not show contract notes in the checkout breakdown", () => {
    const foreign = { ...aggro, venue: "cnftio" as const };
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
    expect(breakdownLines(intent).rows.map((row) => row.value)).toEqual(["◆200", "◆2"]);
    expect(breakdownLines(buyIntent([{ ...aggro, chain: "midnight" }])).rows[0]?.value).toBe("◆200");
  });
});
