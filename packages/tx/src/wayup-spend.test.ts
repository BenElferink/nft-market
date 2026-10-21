import { Address, Assets, Data, DatumHash, InlineDatum, ScriptHash, TransactionHash, UTxO } from "@evolution-sdk/evolution";
import { marketProfileById, marketProfileCan, type Listing } from "@aggro/types";
import { beforeEach, describe, expect, it, vi } from "vitest";
import deployment from "../test-fixtures/wayup-deployment.json";
import witnesses from "../test-fixtures/wayup-mainnet-witnesses.json";
import type { ChainClient } from "./evolution.ts";
import { addressFromPaymentStake, scriptAddressFromHash } from "./scripts.ts";
import { listingFieldsFrom, resolveVenueOrder, venueOrderOwner } from "./venue-spend.ts";
import { WAYUP_HASH } from "./wayup-market.ts";

vi.mock("@aggro/types", async original => { const actual = await original<typeof import("@aggro/types")>(); return { ...actual, marketProfileCan: vi.fn(actual.marketProfileCan) }; });

const witness = witnesses.witnesses[0]!, asset = witness.input.assets[0]!, datum = Data.fromCBORHex(witness.datumCBOR);
const listing: Listing = { id: "wayup", venue: "wayup", marketProfile: "wayup-ask", marketAddress: witness.input.address, marketOwnerKey: "a2b990e0c40026e9e9381abdb18ba9f4bf80bd65f7c19263357f6497", chain: "cardano", seller: witness.outputs[1]!.address, utxo: witness.spentOutput, priceLovelace: "10000000", asset: { policyId: asset.unit.slice(0, 56), assetName: asset.unit.slice(56), unit: asset.unit, quantity: "1" }, collectionPolicyId: asset.unit.slice(0, 56), name: "Historical Wayup NFT", image: "" };
function input(hashed = true) { return new UTxO.UTxO({ transactionId: TransactionHash.fromHex(witness.spentOutput.txHash), index: BigInt(witness.spentOutput.index), address: Address.fromBech32(witness.input.address), assets: Assets.fromHexStrings(asset.unit.slice(0, 56), asset.unit.slice(56), 1n, BigInt(witness.input.lovelace)), datumOption: hashed ? DatumHash.fromHex(witness.datumHash) : new InlineDatum.InlineDatum({ data: datum }) }); }
function client() { return { scriptByHash: vi.fn(async () => ({ language: "PlutusV2", cbor: deployment.cbor })), datumByHash: vi.fn(async () => ({ cbor: witness.datumCBOR })) } as unknown as ChainClient; }
beforeEach(() => { vi.mocked(marketProfileCan).mockReset(); vi.mocked(marketProfileCan).mockImplementation((id, action) => marketProfileById(id)?.actions[action] === true); });

describe("authenticated Wayup spending profile", () => {
  it("keeps candidates disabled until their action gate is reviewed", async () => {
    vi.mocked(marketProfileCan).mockReturnValue(false);
    await expect(resolveVenueOrder(client(), input(), listing, "mainnet", "buy", new Map())).rejects.toThrow(/disabled/);
  });
  it("uses the live exact ABI and separates seller payment identity from stake cancellation authority", async () => {
    const resolved = await resolveVenueOrder(client(), input(), listing, "mainnet", "buy", new Map());
    expect(resolved.profile.abi).toBe("wayup-v2");
    expect(resolved.datumWitness).toMatchObject({ cbor: witness.datumCBOR, hash: witness.datumHash });
    expect(venueOrderOwner(resolved)).toMatchObject({ key: listing.marketOwnerKey, address: listing.seller });
    expect(listingFieldsFrom(input(), listing, resolved)).toMatchObject({ sellerVkh: "48dc188cd7a3fa245498144a5469c34ea11c54975587529269430016", sellerAddress: listing.seller, price: 10_000_000n });
  });
  it("rejects stale advertised owner, profile/address/network and counterfeit datum witnesses", async () => {
    await expect(resolveVenueOrder(client(), input(), { ...listing, marketOwnerKey: "11".repeat(28) }, "mainnet", "unlist", new Map())).rejects.toThrow(/owner changed/);
    await expect(resolveVenueOrder(client(), input(), { ...listing, marketProfile: "jpg-v3-ask" }, "mainnet", "buy", new Map())).rejects.toThrow(/does not match/);
    await expect(resolveVenueOrder(client(), input(), { ...listing, marketAddress: scriptAddressFromHash(ScriptHash.fromHex(WAYUP_HASH), "mainnet") }, "mainnet", "buy", new Map())).rejects.toThrow(/does not match/);
    await expect(resolveVenueOrder(client(), input(), listing, "preview", "buy", new Map())).rejects.toThrow(/another network/);
    const wrong = client(); vi.mocked(wrong.datumByHash!).mockResolvedValue({ cbor: "00" });
    await expect(resolveVenueOrder(wrong, input(), listing, "mainnet", "buy", new Map())).rejects.toThrow(/hash/);
  });
  it("refuses bundle/offer variants and mismatched asset requests even with a candidate gate", async () => {
    const original = input(false), bundle = new UTxO.UTxO({ ...original, assets: Assets.merge(original.assets, Assets.fromHexStrings("aa".repeat(28), "", 1n, 0n)) });
    await expect(resolveVenueOrder(client(), bundle, listing, "mainnet", "unlist", new Map())).rejects.toThrow(/single-NFT/);
    await expect(resolveVenueOrder(client(), input(), listing, "mainnet", "acceptOffer", new Map())).rejects.toThrow(/disabled/);
    const resolved = await resolveVenueOrder(client(), input(), listing, "mainnet", "buy", new Map());
    expect(() => listingFieldsFrom(input(), { ...listing, asset: { ...listing.asset, assetName: "00" } }, resolved)).toThrow(/asset/);
    expect(addressFromPaymentStake("48dc188cd7a3fa245498144a5469c34ea11c54975587529269430016", listing.marketOwnerKey, "mainnet")).toBe(listing.seller);
  });
});
