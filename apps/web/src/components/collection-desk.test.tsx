import { beforeEach } from "vitest";
import { mockBaseLoyalty } from "@/test/loyalty-fixtures";
beforeEach(mockBaseLoyalty);
import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { CollectionDesk } from "./collection-desk";
import { CartProvider } from "@/lib/cart";
import { ToastProvider } from "@/components/toast";
import { MockWalletSession } from "@/components/wallet-session";
import { SERVICE_ADDRESS, VENUE_ADDRESSES, type CollectionRecord, type Listing, type Offer } from "@aggro/types";
import { publicAPI } from "@/lib/public-api";
import type { ActivityEvent } from "@/lib/catalog-types";
import { legacyFeePolicy } from "@aggro/tx";
import * as approved from "@aggro/tx/approved-release";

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

function renderDesk(offers: Offer[], listings: Listing[] = []) {
  return render(
    <ToastProvider>
      <CartProvider>
        <CollectionDesk collection={collection()} listings={listings} offers={offers} events={events} />
      </CartProvider>
    </ToastProvider>,
  );
}

describe("CollectionDesk", () => {
  it("excludes persistent receipts from wallet offer-fill selectors", () => {
    const key = "ab".repeat(28), policyId = legacyFeePolicy(key), unit = policyId + "01".repeat(32);
    vi.spyOn(approved, "approvedFeeAuthorizationKeys").mockReturnValue([key]);
    render(<ToastProvider><CartProvider><MockWalletSession address="addr_alex" chain="cardano" networkId={1} heldUnits={[unit]}><CollectionDesk collection={collection({ policyId })} listings={[]} offers={[offer({ id: "receipt-bid", kind: "collection", amountLovelace: "1000000", policyId })]} events={[]} /></MockWalletSession></CartProvider></ToastProvider>);
    fireEvent.click(screen.getByRole("tab", { name: "Offers" }));
    expect(screen.queryByRole("combobox", { name: "NFT to sell" })).not.toBeInTheDocument();
    expect(screen.queryByTestId("offer-form")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Accept" })).not.toBeInTheDocument();
  });

  it("lists collection offers only, charts depth, and opens activity in a drawer", async () => {
    renderDesk([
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
    fireEvent.click(screen.getByRole("tab", { name: "Offers" }));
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

  it("shows chain on the header and a merged venue badge on asset cards", () => {
    renderDesk([], [listing()]);
    expect(screen.getByTestId("chain-badge")).toHaveAttribute("data-chain", "cardano");
    expect(screen.getByTestId("listing-card").querySelector("[data-testid=chain-badge]")).toBeNull();
    expect(screen.queryByTestId("chain-filter")).not.toBeInTheDocument();
    const cardBadge = screen.getByTestId("listing-card").querySelector("[data-testid=venue-badge]");
    expect(cardBadge).toHaveAttribute("data-chain", "cardano");
    expect(cardBadge).toHaveTextContent("Aggro");
    expect(cardBadge?.querySelector(".chain-currency-symbol")).toHaveAttribute("data-chain", "cardano");
  });

  it("uses one filters drawer on assets with venue, sort, and attributes together", async () => {
    renderDesk(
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

  it("shows the X button only when the collection handle is not the platform default", () => {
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

  it("names the third-party venue on collection offers", () => {
    renderDesk([
      offer({
        id: "jpg",
        venue: "jpg-v3",
        kind: "collection",
        amountLovelace: "18000000",
      }),
    ]);
    fireEvent.click(screen.getByRole("tab", { name: "Offers" }));
    expect(screen.getByTestId("venue-badge")).toHaveTextContent("JPG Store");
    expect(screen.queryByText(/third-party/i)).not.toBeInTheDocument();
  });

  it("shows seller, royalties, and service on a collection offer checkout", async () => {
    renderDesk([]);
    fireEvent.click(screen.getByRole("tab", { name: "Offers" }));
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
    fireEvent.click(screen.getByRole("tab", { name: "Offers" }));
    expect(screen.queryByRole("button", { name: "Accept" })).not.toBeInTheDocument();
    fireEvent.change(screen.getByRole("combobox", { name: "NFT to sell" }), { target: { value: "ask:t1" } });
    expect(screen.getByRole("button", { name: "Accept" })).toHaveClass("btn-up");
    expect(screen.queryByRole("button", { name: "Reject" })).not.toBeInTheDocument();
    expect(screen.getByTestId("offer-row-actions").lastElementChild).toHaveAttribute(
      "data-testid",
      "venue-badge",
    );
    fireEvent.click(screen.getByRole("button", { name: "Accept" }));
    await waitFor(() => expect(screen.getByTestId("tx-confirm")).toHaveTextContent("Confirm accept"));
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("Seller");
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
    fireEvent.click(screen.getByRole("tab", { name: "Offers" }));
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
    fireEvent.click(screen.getByRole("tab", { name: "Offers" }));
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

  it("opens the buy checkout drawer from an asset card", async () => {
    renderDesk([], [listing()]);
    fireEvent.click(screen.getByRole("button", { name: "Buy" }));
    await screen.findByTestId("fee-breakdown");
    expect(screen.getByTestId("tx-confirm")).toHaveTextContent("Confirm buy");
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("Seller");
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("Collection royalties");
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("Aggro service fee");
    expect(screen.queryByRole("link", { name: "Buy" })).not.toBeInTheDocument();
  });

  it("overlaps the logo on the shared collection surface and keeps the policy id from wrapping", () => {
    renderDesk([]);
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

  it("links panels to tabs and switches with arrow keys", () => {
    renderDesk([]);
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

  it("shows empty offer copy until an amount is entered", () => {
    renderDesk([]);
    fireEvent.click(screen.getByRole("tab", { name: "Offers" }));
    expect(screen.getByText("No collection offers yet.")).toHaveClass("text-muted");
    expect(screen.getByLabelText("Amount")).toHaveValue("");
    expect(screen.getByRole("button", { name: "Offer" })).toBeDisabled();
  });

  it("shows multiple collection offers from one offeror at different price targets", () => {
    renderDesk([
      offer({ id: "low", kind: "collection", amountLovelace: "25000000" }),
      offer({ id: "high", kind: "collection", amountLovelace: "40000000" }),
    ]);
    fireEvent.click(screen.getByRole("tab", { name: "Offers" }));

    const rows = screen.getAllByTestId("offer-row");
    expect(rows).toHaveLength(2);
    expect(rows[0]).toHaveTextContent("₳40");
    expect(rows[1]).toHaveTextContent("₳25");
  });
});
