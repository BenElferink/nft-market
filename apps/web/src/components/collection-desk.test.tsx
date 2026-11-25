import { beforeEach } from "vitest";
import { mockBaseLoyalty } from "@/test/loyalty-fixtures";
beforeEach(mockBaseLoyalty);
import { afterEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { CollectionDesk } from "./collection-desk";
import { CartProvider } from "@/lib/cart";
import { ToastProvider } from "@/components/toast";
import { MockWalletSession } from "@/components/wallet-session";
import { SERVICE_ADDRESS, VENUE_ADDRESSES, type CollectionRecord, type Listing, type Offer } from "@aggro/types";
import { publicAPI } from "@/lib/public-api";
import type { ActivityEvent } from "@/lib/catalog-types";
import { legacyFeePolicy } from "@aggro/tx";
import * as approved from "@aggro/tx/approved-release";
import { addressFromPaymentStake } from "@aggro/tx/scripts";

vi.mock("next/navigation", () => ({
  useRouter: () => ({ refresh: vi.fn() }),
}));

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

const policy = "a".repeat(56);

function collection(overrides: Partial<CollectionRecord> = {}): CollectionRecord {
  return {
    policyId: policy,
    chain: "cardano",
    title: "Aggro Heroes",
    description: "The flagship drop.",
    logo: "",
    banner: "",
    socials: {},
    ownerAddress: "addr",
    royaltyBps: 500,
    floorLovelace: "42000000",
    ...overrides,
  };
}

function offer(overrides: Partial<Offer> & Pick<Offer, "id" | "kind" | "amountLovelace">): Offer {
  return {
    venue: "aggro",
    utxo: { txHash: "aa", index: 0 },
    policyId: policy,
    offeror: "addr_offeror",
    ...overrides,
  };
}

const events: ActivityEvent[] = [
  {
    id: "e1",
    label: "Collection bid ₳35",
    venue: "aggro",
    ago: "3m ago",
    at: 1,
    kind: "bid",
    policyId: policy,
  },
];

function listing(overrides: Partial<Listing> = {}): Listing {
  return {
    id: "t1",
    venue: "aggro",
    utxo: { txHash: "aa", index: 0 },
    asset: { quantity: "1",
      policyId: policy,
      assetName: "416c706861",
      unit: `${policy}416c706861`,
    },
    name: "Alpha",
    image: "",
    priceLovelace: "88000000",
    seller: "addr_seller",
    collectionPolicyId: policy,
    ...overrides,
  };
}

/** Lets the window feed take its first page. */
async function settleFeeds() { await act(async () => { await new Promise(resolve => setTimeout(resolve, 0)); }); }
async function openTab(name: string) { fireEvent.click(screen.getByRole("tab", { name })); await settleFeeds(); }

async function renderDesk(offers: Offer[], listings: Listing[] = []) {
  const view = render(
    <ToastProvider>
      <CartProvider>
        <CollectionDesk collection={collection()} listings={listings} offers={offers} events={events} />
      </CartProvider>
    </ToastProvider>,
  );
  await settleFeeds();
  return view;
}

describe("CollectionDesk", () => {
  it("excludes persistent receipts from wallet offer-fill selectors", async () => {
    const key = "ab".repeat(28), policyId = legacyFeePolicy(key), unit = policyId + "01".repeat(32);
    vi.spyOn(approved, "approvedFeeAuthorizationKeys").mockReturnValue([key]);
    render(<ToastProvider><CartProvider><MockWalletSession address="addr_alex" chain="cardano" networkId={1} heldUnits={[unit]}><CollectionDesk collection={collection({ policyId })} listings={[]} offers={[offer({ id: "receipt-bid", kind: "collection", amountLovelace: "1000000", policyId })]} events={[]} /></MockWalletSession></CartProvider></ToastProvider>);
    await openTab("Offers");
    expect(screen.queryByRole("combobox", { name: "NFT to sell" })).not.toBeInTheDocument();
    expect(screen.queryByTestId("offer-form")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Accept" })).not.toBeInTheDocument();
  });

  it("lists collection offers only, charts depth, and opens activity in a drawer", async () => {
    await renderDesk([
      offer({
        id: "col",
        kind: "collection",
        amountLovelace: "35000000",
        offeror: SERVICE_ADDRESS,
      }),
      offer({ id: "asset", kind: "asset", assetName: "416c706861", amountLovelace: "70000000" }),
    ]);
    expect(screen.getByTestId("chain-badge")).toHaveAttribute("data-chain", "cardano");
    expect(screen.getByTestId("chain-badge")).toHaveTextContent("Cardano");
    expect(screen.queryByTestId("chain-filter")).not.toBeInTheDocument();
    await openTab("Offers");
    expect(screen.getByTestId("offer-row")).toHaveTextContent("₳35");
    expect(screen.getByTestId("offer-address")).toHaveTextContent("addr1q9k…lm56p9");
    expect(screen.getByTestId("venue-badge")).toHaveTextContent("Aggro");
    expect(screen.getByTestId("offer-row-actions").lastElementChild).toHaveAttribute(
      "data-testid",
      "venue-badge",
    );
    expect(screen.queryByText(/third-party/i)).not.toBeInTheDocument();
    expect(screen.queryByTestId("collection-x")).not.toBeInTheDocument();
    expect(screen.queryByTestId("offer-row")).not.toHaveTextContent("Asset");
    expect(screen.queryByText("₳70")).not.toBeInTheDocument();
    expect(screen.getByTestId("offer-depth-chart")).toBeInTheDocument();
    fireEvent.click(screen.getByTestId("collection-activity-open"));
    await waitFor(() => expect(screen.getByTestId("collection-activity-drawer")).toBeInTheDocument());
    expect(screen.getByText("Collection bid ₳35")).toBeInTheDocument();
    expect(screen.queryByTestId("chain-filter")).not.toBeInTheDocument();
    expect(screen.queryByTestId("market-activity")).not.toBeInTheDocument();
  });

  it("shows chain on the header and a merged venue badge on asset cards", async () => {
    await renderDesk([], [listing()]);
    expect(screen.getByTestId("chain-badge")).toHaveAttribute("data-chain", "cardano");
    expect(screen.getByTestId("listing-card").querySelector("[data-testid=chain-badge]")).toBeNull();
    expect(screen.queryByTestId("chain-filter")).not.toBeInTheDocument();
    const cardBadge = screen.getByTestId("listing-card").querySelector("[data-testid=venue-badge]");
    expect(cardBadge).toHaveAttribute("data-chain", "cardano");
    expect(cardBadge).toHaveTextContent("Aggro");
    expect(cardBadge?.querySelector(".chain-currency-symbol")).toHaveAttribute("data-chain", "cardano");
  });

  it("uses one filters drawer on assets with venue, sort, and attributes together", async () => {
    await renderDesk(
      [],
      [
        listing({
          traits: [{ trait: "Class", value: "Scout" }],
        }),
        listing({
          id: "t2",
          name: "Bravo",
          venue: "jpg-v3",
          priceLovelace: "120000000",
          traits: [{ trait: "Class", value: "Captain" }],
        }),
      ],
    );
    expect(screen.getAllByTestId("asset-filters-open")).toHaveLength(1);
    expect(screen.queryByTestId("collection-venue-filters-open")).not.toBeInTheDocument();
    fireEvent.click(screen.getByTestId("asset-filters-open"));
    await waitFor(() => expect(screen.getByTestId("asset-filters-drawer")).toBeInTheDocument());
    expect(screen.getByTestId("venue-filter-wrap")).toBeInTheDocument();
    expect(screen.getByTestId("asset-trait-Class")).toBeInTheDocument();
    expect(screen.getByTestId("asset-sort")).toBeInTheDocument();
    expect(screen.queryByTestId("collection-venue-filters-drawer")).not.toBeInTheDocument();
  });

  it("shows the X button only when the collection handle is not the platform default", async () => {
    render(
      <ToastProvider>
        <CartProvider>
          <CollectionDesk
            collection={collection({ socials: { twitter: "CoolDrop" } })}
            listings={[]}
            offers={[]}
            events={events}
          />
        </CartProvider>
      </ToastProvider>,
    );
    expect(screen.getByTestId("collection-x")).toHaveAttribute("href", "https://x.com/CoolDrop");
  });

  it("offers collection settings to the owner only, never to guests or other wallets", async () => {
    const desk = (address: string | null) => (
      <ToastProvider>
        <CartProvider>
          <MockWalletSession address={address} chain={address ? "cardano" : null}>
            <CollectionDesk collection={collection()} listings={[]} offers={[]} events={events} />
          </MockWalletSession>
        </CartProvider>
      </ToastProvider>
    );
    const { rerender } = render(desk(null));
    await settleFeeds();
    expect(screen.queryByTestId("collection-settings-open")).not.toBeInTheDocument();
    rerender(desk("addr_visitor"));
    expect(screen.queryByTestId("collection-settings-open")).not.toBeInTheDocument();
    rerender(desk("addr"));
    expect(screen.getByTestId("collection-settings-open")).toHaveTextContent("Settings");
  });

  it("names the third-party venue on collection offers", async () => {
    await renderDesk([
      offer({
        id: "jpg",
        venue: "jpg-v3",
        kind: "collection",
        amountLovelace: "18000000",
      }),
    ]);
    await openTab("Offers");
    expect(screen.getByTestId("venue-badge")).toHaveTextContent("JPG Store");
    expect(screen.queryByText(/third-party/i)).not.toBeInTheDocument();
  });

  it("shows seller, royalties, and service on a collection offer checkout", async () => {
    await renderDesk([]);
    await openTab("Offers");
    fireEvent.change(screen.getByLabelText("Amount"), { target: { value: "35" } });
    fireEvent.click(screen.getByRole("button", { name: "Offer" }));
    await screen.findByTestId("fee-breakdown");
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("Seller");
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("Collection royalties");
    expect(screen.getByTestId("tx-breakdown-total")).toHaveTextContent("₳40");
    expect(screen.getByTestId("tx-confirm-notes")).toHaveTextContent(/any nft under this policy/i);
  });

  it("lets a collection holder accept a collection bid with a full split and no reject action", async () => {
    render(
      <ToastProvider>
        <CartProvider>
          <MockWalletSession address="addr_seller" chain="cardano">
            <CollectionDesk
              collection={collection()}
              listings={[listing()]}
              offers={[offer({ id: "col", kind: "collection", amountLovelace: "35000000" })]}
              events={events}
            />
          </MockWalletSession>
        </CartProvider>
      </ToastProvider>,
    );
    await openTab("Offers");
    expect(screen.queryByRole("button", { name: "Accept" })).not.toBeInTheDocument();
    fireEvent.change(screen.getByRole("combobox", { name: "NFT to sell" }), { target: { value: "ask:aa#0" } });
    expect(screen.getByRole("button", { name: "Accept" })).toHaveClass("btn-up");
    expect(screen.queryByRole("button", { name: "Reject" })).not.toBeInTheDocument();
    expect(screen.getByTestId("offer-row-actions").lastElementChild).toHaveAttribute(
      "data-testid",
      "venue-badge",
    );
    fireEvent.click(screen.getByRole("button", { name: "Accept" }));
    await waitFor(() => expect(screen.getByTestId("tx-confirm")).toHaveTextContent("Confirm accept"));
    expect(await screen.findByTestId("fee-breakdown")).toHaveTextContent("Seller");
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("Collection royalties");
    expect(screen.getByTestId("tx-breakdown-receive")).toHaveTextContent("₳33.25");
    expect(screen.getByTestId("tx-breakdown-total")).toHaveTextContent("₳7");
  });

  it("lets a wallet that holds an unlisted policy NFT fill a collection bid after a buy", async () => {
    render(
      <ToastProvider>
        <CartProvider>
          <MockWalletSession address="addr_alex" chain="cardano" heldUnits={[`${policy}416c706861`]}>
            <CollectionDesk
              collection={collection()}
              listings={[]}
              offers={[offer({ id: "col", kind: "collection", amountLovelace: "35000000" })]}
              events={events}
            />
          </MockWalletSession>
        </CartProvider>
      </ToastProvider>,
    );
    await openTab("Offers");
    expect(screen.queryByRole("button", { name: "Accept" })).not.toBeInTheDocument();
    fireEvent.change(screen.getByRole("combobox", { name: "NFT to sell" }), { target: { value: `unit:${policy}416c706861` } });
    expect(await screen.findByRole("button", { name: "Accept" })).toHaveClass("btn-up");
    fireEvent.click(screen.getByRole("button", { name: "Accept" }));
    await waitFor(() => expect(screen.getByTestId("tx-confirm")).toHaveTextContent("Confirm accept"));
    expect(screen.getByTestId("tx-confirm-notes")).toHaveTextContent(/current holder/i);
  });

  it("carries the selected wallet NFT through preparation of an existing foreign collection offer", async () => {
    const selectedUnit = policy + "416c706861";
    const external = offer({ id: "foreign-col", kind: "collection", venue: "jamonbread", marketProfile: "jab-offer", marketAddress: VENUE_ADDRESSES["jamonbread-offer"], amountLovelace: "35000000" });
    const prepare = vi.spyOn(publicAPI, "prepareTransaction").mockImplementation(async ({ body }) => ({ ...body.intent, payouts: [{ address: "addr_alex", label: "Seller", lovelace: "32500000", side: "credit" }] }));
    render(<ToastProvider><CartProvider><MockWalletSession address="addr_alex" chain="cardano" networkId={1} heldUnits={[selectedUnit]}><CollectionDesk collection={collection()} listings={[]} offers={[external]} events={events} /></MockWalletSession></CartProvider></ToastProvider>);
    await openTab("Offers");
    expect(screen.queryByRole("button", { name: "Accept" })).not.toBeInTheDocument();
    fireEvent.change(screen.getByRole("combobox", { name: "NFT to sell" }), { target: { value: `unit:${selectedUnit}` } });
    fireEvent.click(await screen.findByRole("button", { name: "Accept" }));
    await waitFor(() => expect(prepare).toHaveBeenCalledTimes(1));
    const build = prepare.mock.calls[0][0].body.intent.build;
    expect(build).toMatchObject({ action: "accept-offer", assetUnit: selectedUnit, offer: external });
    expect(build && "listing" in build ? build.listing : undefined).toBeUndefined();
    await waitFor(() => expect(screen.getByTestId("tx-confirm")).toBeEnabled());
    expect(screen.getByTestId("tx-breakdown-total")).toHaveTextContent("₳0");
  });

  it("requires an exact compatible listed source for an existing JPG collection offer", async () => {
    const source = listing({ venue: "jpg-v2", marketProfile: "jpg-v2-swap", marketAddress: VENUE_ADDRESSES["jpg-v2"], utxo: { txHash: "source", index: 2 } });
    const external = offer({ id: "jpg-collection", kind: "collection", venue: "jpg-v2", marketProfile: "jpg-v2-swap", marketAddress: VENUE_ADDRESSES["jpg-v2"], amountLovelace: "35000000", utxo: { txHash: "offer", index: 1 } });
    const terms = { payouts: [], sellerLovelace: "32500000", royaltyLovelace: "0", venueFeeLovelace: "2500000", depositLovelace: "0", escrowLovelace: "38000000", nftDepositLovelace: "3000000" };
    const prepare = vi.spyOn(publicAPI, "prepareTransaction").mockImplementation(async ({ body }) => {
      if (body.intent.build?.action !== "accept-offer") throw new Error("Unexpected review");
      return { ...body.intent, build: { ...body.intent.build, offer: { ...external, marketTerms: terms }, listing: { ...source, marketTerms: { ...terms, sellerLovelace: "0", venueFeeLovelace: "0", escrowLovelace: "3000000", depositLovelace: "3000000", nftDepositLovelace: "0" } } }, payouts: [{ address: source.seller, label: "Seller", lovelace: "32500000", side: "credit" }] };
    });
    render(<ToastProvider><CartProvider><MockWalletSession address="addr_seller" chain="cardano" networkId={1}><CollectionDesk collection={collection()} listings={[source, listing({ id: "aggro", utxo: { txHash: "aggro", index: 0 } })]} offers={[external]} events={[]} /></MockWalletSession></CartProvider></ToastProvider>);
    await openTab("Offers");
    expect(screen.queryByRole("button", { name: "Accept" })).not.toBeInTheDocument();
    const picker = screen.getByRole("combobox", { name: "NFT to sell" });
    fireEvent.change(picker, { target: { value: "ask:aggro#0" } });
    expect(screen.queryByRole("button", { name: "Accept" })).not.toBeInTheDocument();
    expect(screen.getByTestId("offer-source-unavailable")).toHaveTextContent(/new offer review/);
    expect(prepare).not.toHaveBeenCalled();
    fireEvent.change(picker, { target: { value: "ask:source#2" } });
    fireEvent.click(screen.getByRole("button", { name: "Accept" }));
    await waitFor(() => expect(screen.getByTestId("tx-confirm")).toBeEnabled());
    expect(prepare.mock.calls[0][0].body.intent.build).toMatchObject({ action: "accept-offer", listing: source, offer: external });
    expect(screen.getByTestId("confirm-asset-unit")).toHaveTextContent(source.asset.unit);
    expect(screen.getAllByTestId("order-review")).toHaveLength(2);
  });

  it("does not silently select a new outref when a chosen listed NFT changes", async () => {
    const source = listing();
    const bid = offer({ id: "col", kind: "collection", amountLovelace: "35000000", utxo: { txHash: "offer", index: 0 } });
    const view = (item: Listing) => <ToastProvider><CartProvider><MockWalletSession address="addr_seller" chain="cardano" networkId={1}><CollectionDesk collection={collection()} listings={[item]} offers={[bid]} events={[]} /></MockWalletSession></CartProvider></ToastProvider>;
    const { rerender } = render(view(source));
    await openTab("Offers");
    fireEvent.change(screen.getByRole("combobox", { name: "NFT to sell" }), { target: { value: "ask:aa#0" } });
    expect(screen.getByRole("button", { name: "Accept" })).toBeInTheDocument();
    rerender(view({ ...source, utxo: { txHash: "replacement", index: 1 } }));
    expect(screen.queryByRole("button", { name: "Accept" })).not.toBeInTheDocument();
    fireEvent.change(screen.getByRole("combobox", { name: "NFT to sell" }), { target: { value: "ask:replacement#1" } });
    expect(screen.getByRole("button", { name: "Accept" })).toBeInTheDocument();
  });

  it("uses the selected JPG source authority when a stake-controlled Wayup source sorts first", async () => {
    const wallet = addressFromPaymentStake("11".repeat(28), "77".repeat(28), "mainnet");
    const otherPayment = addressFromPaymentStake("22".repeat(28), "77".repeat(28), "mainnet");
    const wayup = listing({ id: "wayup-first", name: "Wayup first", venue: "wayup", marketProfile: "wayup-ask", marketAddress: VENUE_ADDRESSES.wayup, marketOwnerKey: "77".repeat(28), seller: otherPayment, utxo: { txHash: "wayup", index: 0 }, asset: { policyId: policy, assetName: "42", unit: policy + "42", quantity: "1" } });
    const source = listing({ id: "jpg-second", name: "Selected JPG NFT", venue: "jpg-v2", marketProfile: "jpg-v2-swap", marketAddress: VENUE_ADDRESSES["jpg-v2"], seller: wallet, utxo: { txHash: "jpg", index: 1 } });
    const external = offer({ id: "jpg-offer", kind: "collection", venue: "jpg-v2", marketProfile: "jpg-v2-swap", marketAddress: VENUE_ADDRESSES["jpg-v2"], amountLovelace: "35000000", utxo: { txHash: "offer", index: 0 } });
    const terms = { payouts: [], sellerLovelace: "32500000", royaltyLovelace: "0", venueFeeLovelace: "2500000", depositLovelace: "0", escrowLovelace: "38000000", nftDepositLovelace: "3000000" };
    const prepare = vi.spyOn(publicAPI, "prepareTransaction").mockImplementation(async ({ body }) => {
      if (body.intent.build?.action !== "accept-offer") throw new Error("Unexpected review");
      return { ...body.intent, build: { ...body.intent.build, offer: { ...external, marketTerms: terms }, listing: { ...source, marketTerms: { ...terms, sellerLovelace: "0", venueFeeLovelace: "0", escrowLovelace: "3000000", depositLovelace: "3000000", nftDepositLovelace: "0" } } }, payouts: [{ address: wallet, label: "Seller", lovelace: "32500000", side: "credit" }] };
    });
    render(<ToastProvider><CartProvider><MockWalletSession address={wallet} addresses={[wallet]} chain="cardano" networkId={1}><CollectionDesk collection={collection()} listings={[wayup, source]} offers={[external]} events={[]} /></MockWalletSession></CartProvider></ToastProvider>);
    await openTab("Offers");
    expect(screen.getByRole("option", { name: /Wayup first/ })).toBeInTheDocument();
    fireEvent.change(screen.getByRole("combobox", { name: "NFT to sell" }), { target: { value: "ask:jpg#1" } });
    fireEvent.click(screen.getByRole("button", { name: "Accept" }));
    await waitFor(() => expect(screen.getByTestId("tx-confirm")).toBeEnabled());
    expect(prepare.mock.calls[0][0].body.intent.build).toMatchObject({ action: "accept-offer", listing: source, offer: external });
  });

  it("opens the buy checkout drawer from an asset card", async () => {
    await renderDesk([], [listing()]);
    fireEvent.click(screen.getByRole("button", { name: "Buy" }));
    await screen.findByTestId("fee-breakdown");
    expect(screen.getByTestId("tx-confirm")).toHaveTextContent("Confirm buy");
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("Seller");
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("Collection royalties");
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("Aggro service fee");
    expect(screen.queryByRole("link", { name: "Buy" })).not.toBeInTheDocument();
  });

  it("overlaps the logo on the shared collection surface and keeps the policy id from wrapping", async () => {
    await renderDesk([]);
    expect(screen.getByRole("heading", { name: "Aggro Heroes" }).closest("section")).toHaveClass(
      "surface-panel",
      "collection-profile",
    );
    const idNode = screen.getByTitle(policy);
    expect(idNode.tagName).toBe("CODE");
    expect(idNode).toHaveClass("truncate", "font-mono");
    expect(screen.getByRole("tab", { name: "Assets" })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByRole("tab", { name: "Assets" }).parentElement).toHaveClass("seg-accent");
  });

  it("links panels to tabs and switches with arrow keys", async () => {
    await renderDesk([]);
    const assets = screen.getByRole("tab", { name: "Assets" });
    const offers = screen.getByRole("tab", { name: "Offers" });
    expect(screen.getByRole("tabpanel")).toHaveAttribute("id", assets.getAttribute("aria-controls"));
    assets.focus();
    fireEvent.keyDown(assets, { key: "ArrowRight" });
    expect(offers).toHaveFocus();
    expect(offers).toHaveAttribute("aria-selected", "true");
    expect(screen.getByRole("tabpanel")).toHaveAttribute("aria-labelledby", offers.id);
    fireEvent.click(screen.getByTestId("collection-activity-open"));
    expect(offers).toHaveAttribute("aria-selected", "true");
  });

  it("shows empty offer copy until an amount is entered", async () => {
    await renderDesk([]);
    await openTab("Offers");
    expect(screen.getByText("No collection offers yet.")).toHaveClass("text-muted");
    expect(screen.getByLabelText("Amount")).toHaveValue("");
    expect(screen.getByRole("button", { name: "Offer" })).toBeDisabled();
  });

  it("shows multiple collection offers from one offeror at different price targets", async () => {
    await renderDesk([
      offer({ id: "low", kind: "collection", amountLovelace: "25000000" }),
      offer({ id: "high", kind: "collection", amountLovelace: "40000000" }),
    ]);
    await openTab("Offers");

    const rows = screen.getAllByTestId("offer-row");
    expect(rows).toHaveLength(2);
    expect(rows[0]).toHaveTextContent("₳40");
    expect(rows[1]).toHaveTextContent("₳25");
  });
});
