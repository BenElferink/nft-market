import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { act, cleanup, render, screen } from "@testing-library/react";
import type { ActivityEvent } from "@/lib/catalog-types";
import { ActivityCard } from "./activity-card";
import { ActivityRow } from "./activity-feed";
import { CollectionSyncStatus } from "./collection-sync-status";
import { ListingCard } from "./listing-card";
import { MarketActivity } from "./market-activity";
import { TipAge } from "./protocol-tip-age";
import { SoldAgoQuote } from "./ranked-list-quote";
import { SaleTile } from "./top-sold-desk";
import { MockWalletSession } from "./wallet-session";
import { ToastProvider } from "./toast";
import { CartProvider } from "@/lib/cart";
import type { Listing, Sale } from "@aggro/types";

vi.mock("next/navigation", async original => ({ ...(await original<object>()), useRouter: () => ({ refresh: vi.fn(), push: vi.fn() }) }));

const START = Date.parse("2026-11-22T12:00:00Z");
const AT = START - 5000;
const policy = "a".repeat(56);
const unit = `${policy}41`;
const iso = new Date(AT).toISOString();
const sale: ActivityEvent = { id: "s", kind: "sale", label: "Sold Alpha", venue: "aggro", chain: "cardano", at: AT, ago: "1m ago", unit, policyId: policy, amountLovelace: "88000000" };
const asset = { unit, policyId: policy, assetName: "41", quantity: "1" };

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date", "setTimeout", "clearTimeout"] });
  vi.setSystemTime(START);
});
afterEach(() => { cleanup(); vi.useRealTimers(); });

const surfaces = {
  "activity card": () => <ActivityCard event={sale} />,
  "activity row": () => <ActivityRow event={sale} />,
  "asset headline": () => <MarketActivity events={[sale]} headline="Last sold 1m ago for ₳88. No live ask." />,
  "top sold card": () => <SaleTile sale={{ id: "s", asset, name: "Alpha", venue: "aggro", priceLovelace: "88000000", soldAt: iso } as unknown as Sale} />,
  "top sold row": () => <SoldAgoQuote soldAt={iso} />,
  "listing card": () => (
    <ToastProvider><MockWalletSession><CartProvider>
      <ListingCard listing={{ id: "l", asset, name: "Alpha", venue: "aggro", chain: "cardano", seller: "addr1seller", priceLovelace: "88000000", collectionPolicyId: policy, listedAt: iso } as unknown as Listing} />
    </CartProvider></MockWalletSession></ToastProvider>
  ),
};

it.each(Object.entries(surfaces))("%s follows the clock without new data", (_name, surface) => {
  const { container } = render(surface());
  expect(container).toHaveTextContent("5s ago");
  act(() => { vi.advanceTimersByTime(1000); });
  expect(container).toHaveTextContent("6s ago");
  expect(container).not.toHaveTextContent("1m ago");
});

it("keeps the rest of the asset headline exactly as the API sent it", () => {
  render(<MarketActivity events={[sale]} headline="Last sold 1m ago for ₳88. No live ask." />);
  expect(screen.getByText("Last sold 5s ago for ₳88. No live ask.")).toBeInTheDocument();
});

it("never rewrites a headline that does not match the sale it describes", () => {
  render(<MarketActivity events={[sale]} headline="Last sold 9h ago for ₳88. No live ask." />);
  expect(screen.getByText("Last sold 9h ago for ₳88. No live ask.")).toBeInTheDocument();
});

it("takes the headline's age from the priced sale, not an order total", () => {
  const order: ActivityEvent = { ...sale, id: "o", priceScope: "order", at: START - 2000 };
  render(<MarketActivity events={[order, sale]} headline="Last sold 1m ago for ₳88. No live ask." />);
  expect(screen.getByText("Last sold 5s ago for ₳88. No live ask.")).toBeInTheDocument();
});

it("falls back to the API's text when an event has no timestamp", () => {
  render(<ActivityRow event={{ ...sale, at: 0 }} />);
  expect(screen.getByTestId("event-ago")).toHaveTextContent("1m ago");
});

it("moves the collection re-sync tooltip", () => {
  render(<MockWalletSession><CollectionSyncStatus policyId={policy} chain="cardano" assetsComplete lastSyncedAt={iso} /></MockWalletSession>);
  expect(screen.getByText("Complete").title).toContain("5s ago");
  act(() => { vi.advanceTimersByTime(1000); });
  expect(screen.getByText("Complete").title).toContain("6s ago");
});

it("moves the protocol's observed age", () => {
  render(<TipAge observedAt={iso} />);
  expect(screen.getByTestId("tip-age")).toHaveTextContent("Observed 5 s ago");
  act(() => { vi.advanceTimersByTime(1000); });
  expect(screen.getByTestId("tip-age")).toHaveTextContent("Observed 6 s ago");
});
