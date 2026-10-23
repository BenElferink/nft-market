import { beforeEach } from "vitest";
import { mockBaseLoyalty } from "@/test/loyalty-fixtures";
beforeEach(mockBaseLoyalty);
import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { AssetOffers } from "./asset-offers";
import { MockWalletSession } from "@/components/wallet-session";
import { ToastProvider } from "@/components/toast";
import type { Listing, Offer } from "@aggro/types";
import { VENUE_ADDRESSES } from "@aggro/types";
import { publicAPI } from "@/lib/public-api";
import { legacyFeePolicy } from "@aggro/tx";
import * as approved from "@aggro/tx/approved-release";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

it("prepares a wallet-held NFT for an existing foreign asset offer without consuming a listing", async () => {
  const external: Offer = { ...offer, venue: "jamonbread", marketProfile: "jab-offer", marketAddress: VENUE_ADDRESSES["jamonbread-offer"] };
  const prepare = vi.spyOn(publicAPI, "prepareTransaction").mockImplementation(async ({ body }) => ({ ...body.intent, payouts: [{ address: "addr_seller", label: "Seller", lovelace: "67500000", side: "credit" }] }));
  const submit = vi.fn(async () => ({ status: "error" as const, message: "Wallet fixture stopped" }));
  render(<ToastProvider><MockWalletSession address="addr_seller" chain="cardano" networkId={1} heldUnits={[listing.asset.unit]} submitIntent={submit}><AssetOffers listing={listing} offers={[external]} /></MockWalletSession></ToastProvider>);
  fireEvent.click(screen.getByRole("button", { name: "Accept" }));
  await waitFor(() => expect(prepare).toHaveBeenCalledTimes(1));
  const build = prepare.mock.calls[0][0].body.intent.build;
  expect(build).toMatchObject({ action: "accept-offer", assetUnit: listing.asset.unit, offer: external });
  expect(build && "listing" in build ? build.listing : undefined).toBeUndefined();
  await waitFor(() => expect(screen.getByTestId("tx-confirm")).toBeEnabled());
  expect(screen.queryByRole("button", { name: "Reject" })).not.toBeInTheDocument();
  fireEvent.click(screen.getByTestId("tx-confirm"));
  await waitFor(() => expect(submit).toHaveBeenCalledWith(expect.objectContaining({ aggroService: false, build: expect.objectContaining({ assetUnit: listing.asset.unit }) })));
});

it("keeps foreign offer fills disabled while the matching NFT is still listed", () => {
  const external: Offer = { ...offer, venue: "jamonbread", marketProfile: "jab-offer", marketAddress: VENUE_ADDRESSES["jamonbread-offer"] };
  render(<ToastProvider><MockWalletSession address="addr_seller" chain="cardano" networkId={1} heldUnits={[]}><AssetOffers listing={listing} offers={[external]} /></MockWalletSession></ToastProvider>);
  expect(screen.queryByRole("button", { name: "Accept" })).not.toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Reject" })).not.toBeInTheDocument();
  expect(screen.getByTestId("offer-source-unavailable")).toHaveTextContent(/new offer review/);
});

it("reviews a compatible JPG V2 listed NFT and existing asset offer together", async () => {
  const source: Listing = { ...listing, venue: "jpg-v2", marketProfile: "jpg-v2-swap", marketAddress: VENUE_ADDRESSES["jpg-v2"] };
  const shown: Offer = { ...offer, venue: "jpg-v2", marketProfile: "jpg-v2-swap", marketAddress: VENUE_ADDRESSES["jpg-v2"] };
  const terms = { payouts: [], sellerLovelace: "67500000", royaltyLovelace: "0", venueFeeLovelace: "2500000", depositLovelace: "0", escrowLovelace: "73000000", nftDepositLovelace: "3000000" };
  const sourceTerms = { ...terms, sellerLovelace: "0", venueFeeLovelace: "0", depositLovelace: "3000000", escrowLovelace: "3000000", nftDepositLovelace: "0" };
  const prepare = vi.spyOn(publicAPI, "prepareTransaction").mockImplementation(async ({ body }) => {
    if (body.intent.build?.action !== "accept-offer") throw new Error("Unexpected review");
    return { ...body.intent, build: { ...body.intent.build, offer: { ...shown, marketTerms: terms }, listing: { ...source, marketTerms: sourceTerms } }, payouts: [{ address: source.seller, label: "Seller", lovelace: "67500000", side: "credit" }, { address: source.seller, label: "Source escrow returned to owner", lovelace: "3000000", side: "info" }] };
  });
  const submit = vi.fn(async () => ({ status: "error" as const, message: "Mock wallet rejected signature" }));
  render(<ToastProvider><MockWalletSession address="addr_seller" chain="cardano" networkId={1} heldUnits={[]} submitIntent={submit}><AssetOffers listing={source} offers={[shown]} /></MockWalletSession></ToastProvider>);
  fireEvent.click(screen.getByRole("button", { name: "Accept" }));
  await waitFor(() => expect(screen.getByTestId("tx-confirm")).toBeEnabled());
  expect(prepare.mock.calls[0][0].body.intent.build).toMatchObject({ action: "accept-offer", listing: source, offer: shown, assetUnit: source.asset.unit });
  expect(screen.getAllByTestId("order-review")).toHaveLength(2);
  expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("Sale proceeds₳67.5");
  expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("Original listing ADA returned₳3");
  expect(screen.getByTestId("fee-breakdown")).not.toHaveTextContent("Aggro service fee");
  fireEvent.click(screen.getByTestId("tx-confirm"));
  await waitFor(() => expect(screen.getByTestId("tx-confirm-error")).toHaveTextContent("Mock wallet rejected"));
  expect(submit).toHaveBeenCalledOnce();
});

it("does not let the offeror fill their own existing offer", () => {
  render(<ToastProvider><MockWalletSession address={offer.offeror} chain="cardano" networkId={1} heldUnits={[listing.asset.unit]}><AssetOffers listing={listing} offers={[offer]} /></MockWalletSession></ToastProvider>);
  expect(screen.queryByRole("button", { name: "Accept" })).not.toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Cancel" })).toBeInTheDocument();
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
  seller: "addr_seller",
  collectionPolicyId: "a".repeat(56),
};

const offer: Offer = {
  id: "aggro:bid:asset:2",
  venue: "aggro",
  utxo: { txHash: "bb", index: 0 },
  kind: "asset",
  policyId: listing.asset.policyId,
  assetName: listing.asset.assetName,
  amountLovelace: "70000000",
  offeror: "addr_offeror",
};

const royalty = { bps: 500n, address: "addr_royalty" };

function renderOffers(
  address: string | null = null,
  chain: "cardano" | null = null,
  listingOverride: Listing = listing,
  heldUnits?: readonly string[],
) {
  return render(
    <ToastProvider>
      <MockWalletSession address={address} chain={chain} heldUnits={heldUnits}>
        <AssetOffers listing={listingOverride} offers={[offer]} royalty={royalty} />
      </MockWalletSession>
    </ToastProvider>,
  );
}

describe("AssetOffers", () => {
  it("does not offer receipt acceptance through the listing-owner fallback", () => {
    const key = "ab".repeat(28), policyId = legacyFeePolicy(key), assetName = "01".repeat(32);
    vi.spyOn(approved, "approvedFeeAuthorizationKeys").mockReturnValue([key]);
    const receipt = { ...listing, asset: { policyId, assetName, unit: policyId + assetName, quantity: "1" } };
    const bid = { ...offer, policyId, assetName };
    render(<ToastProvider><MockWalletSession address={receipt.seller} chain="cardano" heldUnits={[receipt.asset.unit]}><AssetOffers listing={receipt} offers={[bid]} /></MockWalletSession></ToastProvider>);
    expect(screen.queryByTestId("offer-form")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Accept" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Reject" })).not.toBeInTheDocument();
  });

  it("lets a guest bid any amount and hides accept/reject", () => {
    renderOffers();
    expect(screen.getByTestId("offer-form")).toBeInTheDocument();
    expect(screen.getByTestId("asset-offer")).toHaveTextContent("₳70");
    expect(screen.getByTestId("venue-badge")).toHaveTextContent("Aggro");
    expect(screen.queryByText(/third-party/i)).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Accept" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Reject" })).not.toBeInTheDocument();
  });

  it("opens a confirm drawer from Make an offer", async () => {
    renderOffers();
    fireEvent.change(screen.getByLabelText("Amount"), { target: { value: "10" } });
    fireEvent.click(screen.getByRole("button", { name: "Offer" }));
    await screen.findByTestId("fee-breakdown");
    expect(screen.getByTestId("tx-confirm")).toHaveTextContent("Confirm offer");
    expect(screen.getByTestId("tx-confirm-drawer")).toHaveTextContent("Offer on Alpha");
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("Seller");
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("Collection royalties");
    expect(screen.getByTestId("tx-breakdown-total")).toHaveTextContent("₳15");
  });

  it("lets the connected holder accept or reject, and hides the bid form", async () => {
    renderOffers("addr_seller", "cardano");
    expect(screen.queryByTestId("offer-form")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Accept" })).toHaveClass("btn-up");
    expect(screen.getByRole("button", { name: "Reject" })).toHaveClass("btn-down");
    expect(screen.getByTestId("offer-row-actions").lastElementChild).toHaveAttribute(
      "data-testid",
      "venue-badge",
    );
    fireEvent.click(screen.getByRole("button", { name: "Accept" }));
    await waitFor(() => expect(screen.getByTestId("tx-confirm")).toHaveTextContent("Confirm accept"));
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("Seller");
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("Collection royalties");
    expect(screen.getByTestId("tx-breakdown-receive")).toHaveTextContent("₳66.5");
    expect(screen.getByTestId("tx-breakdown-total")).toHaveTextContent("₳7");
    fireEvent.click(screen.getByRole("button", { name: "Close drawer" }));
    await waitFor(() => expect(screen.queryByTestId("tx-confirm-drawer")).not.toBeInTheDocument());
    fireEvent.click(screen.getByRole("button", { name: "Reject" }));
    await waitFor(() => expect(screen.getByTestId("tx-confirm")).toHaveTextContent("Confirm reject"));
  });

  it("lets the offeror cancel their own bid", async () => {
    renderOffers("addr_offeror", "cardano");
    expect(screen.getByTestId("offer-form")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Cancel" })).toHaveClass("btn-down");
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.getByTestId("tx-confirm")).toHaveTextContent("Confirm cancel"));
  });

  it("does not list a collection bid on the asset", () => {
    render(
      <ToastProvider>
        <AssetOffers
          listing={listing}
          offers={[{ ...offer, id: "col", kind: "collection", assetName: undefined }]}
        />
      </ToastProvider>,
    );
    expect(screen.queryByTestId("asset-offer")).not.toBeInTheDocument();
    expect(screen.getByText(/no offers on this asset/i)).toBeInTheDocument();
  });

  it("names the third-party venue on asset offers", () => {
    render(
      <ToastProvider>
        <AssetOffers listing={listing} offers={[{ ...offer, venue: "jamonbread" }]} />
      </ToastProvider>,
    );
    expect(screen.getByTestId("venue-badge")).toHaveTextContent("Jam on Bread");
    expect(screen.queryByText(/third-party/i)).not.toBeInTheDocument();
  });

  it("places a new bid on Aggro even when the NFT is listed on an ask-only venue", async () => {
    render(
      <ToastProvider>
        <AssetOffers listing={{ ...listing, venue: "crashr" }} offers={[]} />
      </ToastProvider>,
    );
    const offerBtn = screen.getByRole("button", { name: "Offer" });
    expect(offerBtn).toBeDisabled();
    fireEvent.change(screen.getByLabelText("Amount"), { target: { value: "10" } });
    expect(offerBtn).toBeEnabled();
    expect(screen.queryByTestId("offer-disabled-reason")).not.toBeInTheDocument();
    fireEvent.click(offerBtn);
    await screen.findByTestId("fee-breakdown");
    expect(screen.getByTestId("tx-confirm-drawer")).toHaveTextContent("Offer on Alpha");
    expect(screen.getByTestId("tx-confirm-notes")).toHaveTextContent(/only this nft can fill the bid/i);
  });

  it("lets the buyer accept remaining offers after taking the NFT off the listing contract", async () => {
    renderOffers("addr_alex", "cardano", listing, [listing.asset.unit]);
    expect(await screen.findByRole("button", { name: "Accept" })).toBeInTheDocument();
    expect(screen.queryByTestId("offer-form")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Accept" }));
    await waitFor(() => expect(screen.getByTestId("tx-confirm")).toHaveTextContent("Confirm accept"));
    expect(screen.getByTestId("tx-confirm-notes")).toHaveTextContent(/current holder/i);
  });

  it("hides accept, reject, and cancel on a foreign bid", async () => {
    render(
      <ToastProvider>
        <MockWalletSession address="addr_alex" chain="cardano" heldUnits={[listing.asset.unit]}>
          <AssetOffers
            listing={listing}
            offers={[{ ...offer, id: "jpg:bid:1", venue: "jpg-v2" }]}
            royalty={royalty}
          />
        </MockWalletSession>
      </ToastProvider>,
    );
    expect(await screen.findByText("₳70")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Accept" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Reject" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Cancel" })).not.toBeInTheDocument();
  });

  it("does not let the listing script accept, even if it currently holds the UTxO", async () => {
    renderOffers("addr_alex", "cardano", { ...listing, seller: VENUE_ADDRESSES["jpg-v3"] });
    expect(screen.getByTestId("offer-form")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Accept" })).not.toBeInTheDocument();
  });
});
