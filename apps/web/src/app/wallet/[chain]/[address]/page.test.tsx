import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import type { Listing } from "@aggro/types";
import { addressFromPaymentStake } from "@aggro/tx/scripts";
import { cardanoHexToBech32, stakeAddressFrom } from "@/lib/cardano-address";
import WalletPage, { generateMetadata } from "./page";
import { WalletDesk } from "@/components/wallet-desk";

const io = vi.hoisted(() => ({ listings: vi.fn(), collections: vi.fn(), notFound: vi.fn(() => { throw new Error("NOT_FOUND"); }), redirect: vi.fn((path: string) => { throw new Error(`REDIRECT:${path}`); }) }));
vi.mock("next/navigation", () => ({ notFound: io.notFound, redirect: io.redirect }));
vi.mock("@/lib/catalog-loaders", () => ({ loadWalletListings: io.listings, loadCollectionsByPolicyIds: io.collections }));
vi.mock("@/components/wallet-desk", () => ({ WalletDesk: vi.fn(({ address, listings }: { address: string; listings: Listing[] }) => <div data-testid="wallet-desk" data-address={address}>{listings.length ? listings.map(row => <span key={row.id}>{row.name}</span>) : "Empty wallet inventory"}</div>) }));

const payment = "11".repeat(28), stakeKey = "22".repeat(28);
const base = addressFromPaymentStake(payment, stakeKey, "mainnet");
const stake = stakeAddressFrom(base)!;
const enterprise = addressFromPaymentStake(payment, null, "mainnet");
const pointer = cardanoHexToBech32("41" + payment + "010203")!;
const recovery: Listing = { id: "recovery", venue: "jamonbread", chain: "cardano", utxo: { txHash: "ab".repeat(32), index: 1 }, asset: { policyId: "cd".repeat(28), assetName: "01", unit: "cd".repeat(28) + "01", quantity: "500" }, name: "Recoverable tokens", image: "", seller: enterprise, recoveryOnly: true, priceLovelace: "0", collectionPolicyId: "cd".repeat(28), marketProfile: "jab-instant-buy", marketAddress: "source-script", marketOwnerKey: payment };
const params = (address: string, chain = "cardano") => ({ params: Promise.resolve({ chain, address }) });

beforeEach(() => { vi.clearAllMocks(); io.listings.mockResolvedValue([]); io.collections.mockResolvedValue([]); });
afterEach(cleanup);

describe("wallet route address admission", () => {
  it.each([enterprise, pointer])("admits a validated stake-less payment wallet without inventing stake: %s", async address => {
    io.listings.mockResolvedValue([recovery]);
    render(await WalletPage(params(address)));
    expect(screen.getByTestId("wallet-desk")).toHaveAttribute("data-address", address);
    expect(screen.getByText("Recoverable tokens")).toBeInTheDocument();
    expect(io.listings).toHaveBeenCalledExactlyOnceWith(address);
    expect(vi.mocked(WalletDesk).mock.calls[0]?.[0]).toMatchObject({ address, chain: "cardano", listings: [recovery] });
    expect(io.redirect).not.toHaveBeenCalled();
    const metadata = await generateMetadata(params(address));
    expect(metadata.alternates?.canonical).toBe(`https://aggro.pro/wallet/cardano/${address}`);
  });

  it("preserves key-stake pages and base-address canonical redirects", async () => {
    render(await WalletPage(params(stake)));
    expect(io.listings).toHaveBeenCalledExactlyOnceWith(stake);
    await expect(WalletPage(params(base))).rejects.toThrow(`REDIRECT:/wallet/cardano/${stake}`);
    expect((await generateMetadata(params(base))).alternates?.canonical).toBe(`https://aggro.pro/wallet/cardano/${stake}`);
  });

  it("admits key-payment/script-stake addresses without pretending the script stake is a wallet identity", async () => {
    const address = cardanoHexToBech32("21" + payment + stakeKey)!;
    render(await WalletPage(params(address)));
    expect(io.listings).toHaveBeenCalledExactlyOnceWith(address);
    expect(io.redirect).not.toHaveBeenCalled();
  });

  const invalid = [
    "bad", "%zz", "addr1bad", enterprise.slice(0, -1) + (enterprise.endsWith("a") ? "b" : "a"),
    addressFromPaymentStake(payment, null, "preprod"),
    cardanoHexToBech32("40" + payment + "010203")!,
    cardanoHexToBech32("e0" + stakeKey)!,
    cardanoHexToBech32("71" + payment)!,
    cardanoHexToBech32("11" + payment + stakeKey)!,
    cardanoHexToBech32("51" + payment + "010203")!,
    // Valid bech32 checksums with malformed payment/stake/pointer payloads.
    cardanoHexToBech32("61" + payment + "00")!,
    cardanoHexToBech32("e1" + stakeKey + "00")!,
    cardanoHexToBech32("41" + payment + "0102")!,
    cardanoHexToBech32("41" + payment + "80000102")!,
    cardanoHexToBech32("41" + payment + "ffffffff7f0102")!,
    cardanoHexToBech32("41" + payment + "01020300")!,
  ];
  it.each(invalid)("rejects malformed/script/wrong-network address before lookup: %s", async address => {
    await expect(WalletPage(params(address))).rejects.toThrow("NOT_FOUND");
    expect(io.listings).not.toHaveBeenCalled();
    expect((await generateMetadata(params(address))).title).toBe("Not found");
  });

  it("preserves non-Cardano route handling", async () => {
    await expect(WalletPage(params(enterprise, "midnight"))).rejects.toThrow("NOT_FOUND");
    expect(io.listings).not.toHaveBeenCalled();
  });

  it("passes a genuine empty result to the inventory renderer", async () => {
    render(await WalletPage(params(enterprise)));
    expect(screen.getByText("Empty wallet inventory")).toBeInTheDocument();
    expect(io.collections).toHaveBeenCalledExactlyOnceWith([]);
  });

  it("propagates lookup failure to the existing route error boundary", async () => {
    io.listings.mockRejectedValue(new Error("Wallet API unavailable"));
    await expect(WalletPage(params(pointer))).rejects.toThrow("Wallet API unavailable");
    expect(WalletDesk).not.toHaveBeenCalled();
    expect(io.collections).not.toHaveBeenCalled();
  });
});
