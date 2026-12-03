import { beforeEach } from "vitest";
import { mockBaseLoyalty } from "@/test/loyalty-fixtures";
beforeEach(mockBaseLoyalty);
import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { WalletDesk } from "./wallet-desk";
import { MockWalletSession } from "@/components/wallet-session";
import { ToastProvider } from "@/components/toast";
import { CartProvider } from "@/lib/cart";
import type { Listing } from "@aggro/types";
import { VENUE_ADDRESSES } from "@aggro/types";
import { cardanoHexToBech32, stakeAddressFrom } from "@/lib/cardano-address";
import { addressFromPaymentStake } from "@aggro/tx/scripts";

const staged = vi.hoisted(() => ({ activeUnit: "" }));
vi.mock("@/components/staged-migration-control", async () => {
  const { useEffect } = await import("react");
  return {
    StagedMigrationControl({ listing, compact, onActiveChange }: { listing: Listing; compact?: boolean; onActiveChange?: (active: boolean) => void }) {
      const active = staged.activeUnit === listing.asset.unit;
      useEffect(() => { onActiveChange?.(active); }, [active, onActiveChange]);
      return <div data-testid="wallet-staged-entry" data-unit={listing.asset.unit} data-profile={listing.marketProfile} data-compact={compact}>Staged recovery</div>;
    },
  };
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  staged.activeUnit = "";
});

const listing: Listing = {
  id: "t1",
  venue: "aggro",
  utxo: { txHash: "aa", index: 0 },
  asset: { quantity: "1",
    policyId: "a".repeat(56),
    assetName: "416c706861",
    unit: `${"a".repeat(56)}416c706861`,
  },
  name: "Alpha",
  image: "",
  priceLovelace: "88000000",
  seller: "addr1mine",
  collectionPolicyId: "a".repeat(56),
};

function mockHoldings(assets: unknown[] = []) {
  vi.stubGlobal(
    "fetch",
    vi.fn().mockImplementation(async () => new Response(JSON.stringify({
        assets,
        addresses: ["addr1mine"],
        stakeAddress: null,
      }), { headers: { "content-type": "application/json" } })),
  );
}

describe("WalletDesk", () => {
  it("mounts the compact shared staged flow for an owned recoverable legacy ask", async () => {
    const owner = addressFromPaymentStake("33".repeat(28), null, "mainnet");
    mockHoldings();
    render(<ToastProvider><MockWalletSession address={owner} chain="cardano" networkId={1}>
      <WalletDesk address={owner} listings={[{ ...listing, seller: owner, venue: "jpg-v2", marketProfile: "jpg-legacy-buysell", marketAddress: VENUE_ADDRESSES["jpg-v2-buysell"] }]} />
    </MockWalletSession></ToastProvider>);
    const entry = await screen.findByTestId("wallet-staged-entry");
    expect(entry).toHaveAttribute("data-profile", "jpg-legacy-buysell");
    expect(entry).toHaveAttribute("data-unit", listing.asset.unit);
    expect(entry).toHaveAttribute("data-compact", "true");
    expect(screen.queryByRole("button", { name: "Migrate to Aggro", exact: true })).not.toBeInTheDocument();
  });

  it("preserves staged resume on an unlisted holding and suppresses competing ordinary listing", async () => {
    const unit = "b".repeat(56) + "01";
    staged.activeUnit = unit;
    mockHoldings([{ unit, policyId: "b".repeat(56), assetName: "01", name: "Recovered", quantity: "1" }]);
    render(<ToastProvider><MockWalletSession address="addr1mine" chain="cardano" networkId={1} heldUnits={[unit]}>
      <WalletDesk address="addr1mine" listings={[]} />
    </MockWalletSession></ToastProvider>);
    fireEvent.click(screen.getByRole("tab", { name: /unlisted/i }));
    const entry = await screen.findByTestId("wallet-staged-entry");
    expect(entry).toHaveAttribute("data-unit", unit);
    expect(entry).not.toHaveAttribute("data-profile");
    expect(entry).toHaveAttribute("data-compact", "true");
    expect(screen.queryByRole("button", { name: "List", exact: true })).not.toBeInTheDocument();
  });

  it("keeps a large wallet in page flow and mounts only the rows near the viewport", async () => {
    const policy = "c".repeat(56);
    mockHoldings(Array.from({ length: 400 }, (_, index) => {
      const assetName = index.toString(16).padStart(4, "0");
      return { unit: policy + assetName, policyId: policy, assetName, name: `Held ${index}`, quantity: "1" };
    }));
    render(<ToastProvider><CartProvider><MockWalletSession address="addr1mine" chain="cardano" networkId={1}>
      <WalletDesk address="addr1mine" listings={[]} />
    </MockWalletSession></CartProvider></ToastProvider>);
    fireEvent.click(screen.getByRole("tab", { name: /unlisted/i }));
    const feed = screen.getByTestId("wallet-feed");
    await waitFor(() => expect(feed).toHaveAttribute("data-total", "400"));
    const mounted = Number(feed.getAttribute("data-mounted"));
    expect(mounted).toBeGreaterThan(0);
    expect(mounted).toBeLessThan(60);
  });

  it("lets anyone view listed asks without connecting", async () => {
    mockHoldings();
    render(
      <ToastProvider>
        <CartProvider>
          <MockWalletSession>
            <WalletDesk address="addr1mine" listings={[listing]} />
          </MockWalletSession>
        </CartProvider>
      </ToastProvider>,
    );
    expect(await screen.findByText("Alpha")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Buy" })).toHaveAttribute("href", `/asset/cardano/${listing.asset.unit}`);
    expect(screen.getByRole("button", { name: /add to cart/i })).toBeInTheDocument();
    expect(screen.queryByTestId("chain-filter")).not.toBeInTheDocument();
    expect(screen.getByTestId("chain-badge")).toHaveAttribute("data-chain", "cardano");
    expect(screen.getByTestId("chain-badge")).toHaveTextContent("Cardano");
    expect(screen.getByTestId("wallet-asset").querySelector("[data-testid=chain-badge]")).toBeNull();
    expect(screen.getByTestId("wallet-feed")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Unlist" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "List" })).not.toBeInTheDocument();
  });

  it("uses the shared frame with current listing status, quote, metadata and separate native links", async () => {
    mockHoldings();
    const listedAt = "2026-10-18T12:00:00.000Z";
    render(<ToastProvider><CartProvider><MockWalletSession>
      <WalletDesk address="addr1mine" listings={[{ ...listing, listedAt }]} collections={[{ policyId: listing.collectionPolicyId!, title: "Alpha collection", ownerAddress: "addr1owner", royaltyBps: 0 }]} />
    </MockWalletSession></CartProvider></ToastProvider>);
    const card = await screen.findByTestId("wallet-asset");
    expect(card.tagName).toBe("ARTICLE");
    expect(card).toHaveAttribute("data-asset-card", "true");
    expect(within(card).getByTestId("wallet-asset-status")).toHaveTextContent("Listed");
    expect(within(card).getByText("Current ask")).toBeInTheDocument();
    expect(within(card).getByText("₳88")).toBeInTheDocument();
    expect(within(card).getByTestId("venue-badge")).toHaveTextContent("Aggro");
    expect(within(card).getByTestId("wallet-listed-ago")).toHaveAttribute("dateTime", listedAt);
    expect(within(card).getByRole("link", { name: "Alpha collection" })).toHaveAttribute("href", `/collections/cardano/${listing.collectionPolicyId}`);
    expect(within(card).getByRole("link", { name: "Alpha", exact: true })).toHaveAttribute("href", `/asset/cardano/${listing.asset.unit}`);
    expect(within(card).getByRole("link", { name: "View Alpha" })).toHaveAttribute("href", `/asset/cardano/${listing.asset.unit}`);
    expect(card.querySelector("a a, a button, a input")).toBeNull();
    expect(within(card).getByRole("button", { name: /add to cart/i }).closest("a")).toBeNull();
    // The shared layout: venue beside the names, actions beside the one-line price.
    expect(within(card).getByTestId("venue-badge").parentElement!.previousElementSibling).toContainElement(within(card).getByRole("link", { name: "Alpha", exact: true }));
    expect(within(card).getByTestId("wallet-asset-actions").previousElementSibling).toContainElement(within(card).getByText("₳88"));
    expect(within(card).getByRole("link", { name: "Buy" })).toHaveClass("btn-primary", "btn-card");
  });

  it("does not present a zero-priced row as a current ask", async () => {
    mockHoldings();
    render(<ToastProvider><MockWalletSession>
      <WalletDesk address="addr1mine" listings={[{ ...listing, priceLovelace: "0" }]} />
    </MockWalletSession></ToastProvider>);
    const card = await screen.findByTestId("wallet-asset");
    expect(within(card).getByTestId("wallet-asset-status")).toHaveTextContent("Unlisted");
    expect(within(card).queryByText("Current ask")).not.toBeInTheDocument();
    expect(within(card).queryByTestId("venue-badge")).not.toBeInTheDocument();
    expect(within(card).queryByRole("link", { name: "Buy" })).not.toBeInTheDocument();
  });

  it("shows owner list/unlist when the connected CIP-30 set matches the page", async () => {
    mockHoldings([
      {
        unit: `${"b".repeat(56)}01`,
        policyId: "b".repeat(56),
        assetName: "01",
        name: "Held", quantity: "1",
      },
    ]);
    render(
      <ToastProvider>
        <MockWalletSession
          address="addr1mine"
          chain="cardano"
          networkId={1}
          heldUnits={[`${"b".repeat(56)}01`]}
        >
          <WalletDesk address="addr1mine" listings={[listing]} />
        </MockWalletSession>
      </ToastProvider>,
    );
    expect(await screen.findByText("Alpha")).toBeInTheDocument();
    expect(screen.queryByTestId("chain-filter")).not.toBeInTheDocument();
    expect(screen.getByTestId("chain-badge")).toHaveAttribute("data-chain", "cardano");
    expect(screen.getByTestId("wallet-asset").querySelector("[data-testid=chain-badge]")).toBeNull();
    expect(screen.queryByRole("heading", { name: "Your Aggro fees" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Unlist" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Update price" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Unlist" }));
    expect(await screen.findByTestId("fee-breakdown")).toHaveTextContent("Ask");
    expect(screen.getByTestId("tx-breakdown-total")).toHaveTextContent("₳5");
    fireEvent.click(screen.getByRole("button", { name: "Close drawer" }));
    fireEvent.click(screen.getByRole("tab", { name: /unlisted/i }));
    expect(await screen.findByText("Held")).toBeInTheDocument();
    const heldCard = screen.getByTestId("wallet-asset");
    expect(heldCard).toHaveAttribute("data-asset-card", "true");
    expect(within(heldCard).getByTestId("wallet-asset-status")).toHaveTextContent("Unlisted");
    expect(within(heldCard).queryByText("Current ask")).not.toBeInTheDocument();
    expect(within(heldCard).queryByTestId("venue-badge")).not.toBeInTheDocument();
    expect(heldCard.querySelector("a a, a button, a input")).toBeNull();
    expect(screen.getAllByRole("link", { name: "Held" })[0]).toHaveAttribute(
      "href",
      `/asset/cardano/${"b".repeat(56)}01`,
    );
    expect(screen.getByRole("button", { name: "List" })).toBeDisabled();
    fireEvent.change(screen.getByRole("textbox"), { target: { value: "invalid" } });
    expect(screen.getByRole("button", { name: "List" })).toBeDisabled();
    expect(heldCard.querySelector(".text-danger")).not.toBeNull();
    fireEvent.change(screen.getByRole("textbox"), { target: { value: "12" } });
    fireEvent.click(screen.getByRole("button", { name: "List" }));
    expect(await screen.findByTestId("fee-breakdown")).toHaveTextContent("Ask");
    expect(screen.getByTestId("tx-breakdown-total")).toHaveTextContent("₳5");
  });

  it("hides List when the connected balance does not hold the NFT", async () => {
    mockHoldings([
      {
        unit: `${"b".repeat(56)}01`,
        policyId: "b".repeat(56),
        assetName: "01",
        name: "Held", quantity: "1",
      },
    ]);
    render(
      <ToastProvider>
        <MockWalletSession address="addr1mine" chain="cardano" networkId={1}>
          <WalletDesk address="addr1mine" listings={[]} />
        </MockWalletSession>
      </ToastProvider>,
    );
    fireEvent.click(await screen.findByRole("tab", { name: /unlisted/i }));
    expect(await screen.findByText("Held")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "List" })).not.toBeInTheDocument();
  });

  it("keeps unsupported third-party migration disabled", async () => {
    mockHoldings();
    render(
      <ToastProvider>
        <MockWalletSession address="addr1mine" chain="cardano" networkId={1}>
          <WalletDesk address="addr1mine" listings={[{ ...listing, venue: "cnftio" }]} />
        </MockWalletSession>
      </ToastProvider>,
    );
    expect(await screen.findByText("Alpha")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Migrate to Aggro" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Update price" })).not.toBeInTheDocument();
  });

  it("lets a different connected wallet buy instead of unlist", async () => {
    mockHoldings();
    render(
      <ToastProvider>
        <CartProvider>
          <MockWalletSession address="addr1other" chain="cardano" networkId={1}>
            <WalletDesk address="addr1mine" listings={[listing]} />
          </MockWalletSession>
        </CartProvider>
      </ToastProvider>,
    );
    expect(await screen.findByText("Alpha")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Buy" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /add to cart/i })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Unlist" })).not.toBeInTheDocument();
  });

  it("badges the wallet chain from the page address", async () => {
    mockHoldings();
    render(
      <ToastProvider>
        <MockWalletSession>
          <WalletDesk address="bc1qaggro" listings={[]} />
        </MockWalletSession>
      </ToastProvider>,
    );
    expect(await screen.findByTestId("chain-badge")).toHaveAttribute("data-chain", "cardano");
    expect(screen.queryByTestId("chain-filter")).not.toBeInTheDocument();
  });

  it("names raw public-API asset references using their on-chain asset name", async () => {
    const unit = `${"b".repeat(56)}48656c64`;
    mockHoldings([{ unit, policyId: "b".repeat(56), assetName: "48656c64", quantity: "1" }]);
    render(<ToastProvider><MockWalletSession address="addr1mine" chain="cardano" networkId={1} heldUnits={[unit]}><WalletDesk address="addr1mine" listings={[]} /></MockWalletSession></ToastProvider>);
    fireEvent.click(screen.getByRole("tab", { name: /unlisted/i }));
    expect(await screen.findByText("Held")).toBeInTheDocument();
    const heldCard = screen.getByTestId("wallet-asset");
    expect(heldCard).toHaveAttribute("data-asset-card", "true");
    expect(within(heldCard).getByTestId("wallet-asset-status")).toHaveTextContent("Unlisted");
    expect(within(heldCard).queryByText("Current ask")).not.toBeInTheDocument();
    expect(within(heldCard).queryByTestId("venue-badge")).not.toBeInTheDocument();
    expect(heldCard.querySelector("a a, a button, a input")).toBeNull();
    expect(screen.getAllByRole("link", { name: "Held" })[0]).toHaveAttribute("href", `/asset/cardano/${unit}`);
    const call = vi.mocked(fetch).mock.calls.find(([url]) => new URL(String(url)).pathname.endsWith("/holdings"));
    expect(call).toBeDefined();
    expect(new URL(String(call![0])).pathname).toBe("/wallet/cardano/holdings");
    expect(new URL(String(call![0])).searchParams.get("address")).toBe("addr1mine");
  });

  it("shows a lookup failure rather than a successful empty holdings state", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => new Response('{"error":"Holdings unavailable."}', { status: 500, headers: { "content-type": "application/json" } })));
    render(<ToastProvider><MockWalletSession><WalletDesk address="addr1mine" listings={[]} /></MockWalletSession></ToastProvider>);
    fireEvent.click(screen.getByRole("tab", { name: /unlisted/i }));
    await waitFor(() => expect(screen.getByText("Wallet lookup failed.")).toBeInTheDocument());
    expect(screen.queryByText("No unlisted NFTs found in this wallet.")).not.toBeInTheDocument();
  });
});


describe("WalletDesk owner discovery and recovery", () => {
  const payment = "11".repeat(28), stake = "22".repeat(28);
  const base = addressFromPaymentStake(payment, stake, "mainnet"), enterprise = addressFromPaymentStake(payment, null, "mainnet");
  const page = stakeAddressFrom(base)!;
  const recovery: Listing = { ...listing, id: "recovery-token", seller: enterprise, recoveryOnly: true, priceLovelace: "0", marketProfile: "jpg-v2-swap", marketAddress: VENUE_ADDRESSES["jpg-v2-swap"], marketOwnerKey: payment, asset: { ...listing.asset, quantity: "500" }, name: "Escrow tokens" };

  function lookup(publicAddresses: string[] = [], rows = [recovery]) {
    vi.stubGlobal("fetch", vi.fn(async raw => {
      const url = new URL(String(raw));
      const body = url.pathname.endsWith("/listings") ? rows : { assets: [], addresses: publicAddresses, stakeAddress: page };
      return new Response(JSON.stringify(body), { headers: { "content-type": "application/json" } });
    }));
  }

  it("discovers enterprise/pointer projections using own-page CIP-30 addresses and keeps token recovery actionable", async () => {
    lookup();
    render(<ToastProvider><MockWalletSession address={base} addresses={[base]} chain="cardano" networkId={1}>
      <WalletDesk address={page} listings={[]} />
    </MockWalletSession></ToastProvider>);
    expect(await screen.findByText("Escrow tokens")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Recover assets" })).toBeEnabled();
    expect(screen.queryByRole("textbox")).not.toBeInTheDocument();
    expect(screen.queryByText("Current ask")).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Buy" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /add to cart/i })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Migrate to Aggro" })).not.toBeInTheDocument();
    const requests = vi.mocked(fetch).mock.calls.map(([raw]) => new URL(String(raw))).filter(url => url.pathname.endsWith("/listings"));
    expect(requests).toHaveLength(1);
    expect(requests[0]?.searchParams.get("address")).toBe(page);
    expect(requests[0]?.searchParams.get("paymentAddresses")).toBe(base);
    expect(requests[0]?.searchParams.has("marketOwnerKey")).toBe(false);
    expect(screen.getByTestId("wallet-asset").querySelector("a a, a button, a input, p ul, p div")).toBeNull();
  });

  it("keeps public holdings matches visible but never treats a shared stake or query result as authority", async () => {
    const wrong = addressFromPaymentStake("33".repeat(28), stake, "mainnet");
    lookup([base]);
    render(<ToastProvider><MockWalletSession address={wrong} chain="cardano" networkId={1}>
      <WalletDesk address={page} listings={[]} />
    </MockWalletSession></ToastProvider>);
    expect(await screen.findByText("Escrow tokens")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Recover assets" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Unlist" })).not.toBeInTheDocument();
  });

  it("uses public addresses on someone else's page without adding the connected payment set", async () => {
    const other = addressFromPaymentStake("44".repeat(28), "55".repeat(28), "mainnet");
    lookup([base]);
    render(<ToastProvider><MockWalletSession address={other} chain="cardano" networkId={1}>
      <WalletDesk address={page} listings={[]} />
    </MockWalletSession></ToastProvider>);
    expect(await screen.findByText("Escrow tokens")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Recover assets" })).not.toBeInTheDocument();
    const requests = vi.mocked(fetch).mock.calls.map(([raw]) => new URL(String(raw))).filter(url => url.pathname.endsWith("/listings"));
    expect(requests).toHaveLength(1);
    expect(requests[0]?.searchParams.get("paymentAddresses")).toBe(base);
  });

  it("retains a full pointer seller and controls recovery through the same actual payment key", async () => {
    const pointer = cardanoHexToBech32("41" + payment + "010203")!;
    lookup([], [{ ...recovery, seller: pointer }]);
    render(<ToastProvider><MockWalletSession address={base} chain="cardano" networkId={1}>
      <WalletDesk address={page} listings={[]} />
    </MockWalletSession></ToastProvider>);
    expect(await screen.findByRole("button", { name: "Recover assets" })).toBeEnabled();
  });
});
