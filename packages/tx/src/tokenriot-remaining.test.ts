import { Data } from "@evolution-sdk/evolution";
import { describe, expect, it } from "vitest";
import fixture from "../test-fixtures/tokenriot-mainnet.json";
import { hexToBytes } from "./hex.ts";
import { planTokenRiotCancelTimeLock } from "./tokenriot-lock.ts";
import { planTokenRiotTokenBuy } from "./tokenriot-token-buy.ts";
import { planTokenRiotCancelValueOffer, planTokenRiotValueOffer } from "./tokenriot-value-offer.ts";
import { authenticateTokenRiotOrder, tokenRiotPayToAddress, tokenRiotPayToData, type TokenRiotInput } from "./tokenriot-market.ts";

const c = (index: number, fields: Data.Data[]) => new Data.Constr({ index: BigInt(index), fields });
const source = fixture.witnesses[0]!.input, configuration = fixture.configuration;
const validity = { from: 1_800_000_000_000n, until: 1_800_000_120_000n };
const buyer = { payment: "11".repeat(28), stake: "22".repeat(28) }, buyerAddress = tokenRiotPayToAddress(buyer);
const owner = authenticateTokenRiotOrder(source).datum.owner, ownerAddress = tokenRiotPayToAddress(owner);
const paymentPolicy = "cd".repeat(28), paymentUnit = paymentPolicy + "41";
function rewrite(input: TokenRiotInput, index: number, value: Data.Data): TokenRiotInput {
  const parsed = Data.fromCBORHex(input.datumCbor);
  if (!(parsed instanceof Data.Constr)) throw new Error("Expected datum constructor");
  const { datumHash: _hash, ...rest } = input;
  return { ...rest, datumCbor: Data.toCBORHex(c(Number(parsed.index), parsed.fields.map((field, i) => i === index ? value : field))) };
}
const native = (name = "41", amount = 100n, any = 0n) => rewrite(source, 1, c(0, [hexToBytes(paymentPolicy), (name === "" ? new Uint8Array() : hexToBytes(name)), amount, any]));
function offer(): TokenRiotInput {
  return { txHash: "ab".repeat(32), index: 1, address: source.address, lovelace: "2000000", assets: [{ unit: paymentUnit, quantity: "500" }], datumType: "inline", datumCbor: Data.toCBORHex(c(2, [tokenRiotPayToData(buyer), c(0, [hexToBytes(source.txHash), BigInt(source.index)]), c(0, [1n]), c(0, [new Uint8Array(), new Uint8Array(), 0n, 0n])])) };
}

describe("Token Riot remaining independently evaluated lifecycle branches", () => {
  it("separates paid active-lock C8 recovery from free unlocked C0", () => {
    const locked = rewrite(source, 2, c(0, [validity.from - 1n, validity.until + 1n]));
    const plan = planTokenRiotCancelTimeLock({ order: locked, configuration, walletAddress: ownerAddress, validity });
    expect(plan.spends[0]!.redeemer.index).toBe(8n);
    expect(plan).toMatchObject({ kind: "unlist", price: 0n, venueFeeLovelace: 5_000_000n, escrowLovelace: BigInt(source.lovelace), configurationRef: { txHash: configuration.txHash, index: configuration.index } });
    expect(plan.outputs[0]).toMatchObject({ address: ownerAddress, lovelace: BigInt(source.lovelace), assets: source.assets });
    expect(() => planTokenRiotCancelTimeLock({ order: source, configuration, walletAddress: ownerAddress, validity })).toThrow(/ordinary/);
    expect(() => planTokenRiotCancelTimeLock({ order: locked, configuration, walletAddress: buyerAddress, validity })).toThrow(/owner/);
  });

  it("retains exact raw token units without treating their quantity as ADA", () => {
    const plan = planTokenRiotTokenBuy({ order: native(), configuration, buyerAddress, validity });
    expect(plan).toMatchObject({ price: 0n, priceLovelace: 0n, priceAssets: [{ unit: paymentUnit, quantity: "100" }], paymentUnit, paymentQuantity: 100n, venueFeeLovelace: 1_000_000n });
    expect(plan.outputs[0]).toMatchObject({ address: ownerAddress, lovelace: 0n, assets: [{ unit: paymentUnit, quantity: "100" }], exactLovelace: false });
    expect(plan.outputs[1]).toMatchObject({ address: buyerAddress, lovelace: BigInt(source.lovelace), assets: source.assets });
    expect(plan.spends[0]!.redeemer.index).toBe(6n);
    expect(planTokenRiotTokenBuy({ order: native("", 9_007_199_254_740_993n), configuration, buyerAddress, validity }).priceAssets).toEqual([{ unit: paymentPolicy, quantity: "9007199254740993" }]);
    expect(() => planTokenRiotTokenBuy({ order: native(), configuration, buyerAddress, validity, selectedPaymentUnit: paymentPolicy + "42" })).toThrow(/Select/);
  });

  it("requires explicit same-policy payment selection for policy-priced asks", () => {
    const order = native("", 100n, 1n);
    expect(() => planTokenRiotTokenBuy({ order, configuration, buyerAddress, validity })).toThrow(/Select/);
    expect(() => planTokenRiotTokenBuy({ order, configuration, buyerAddress, validity, selectedPaymentUnit: "ab".repeat(28) + "41" })).toThrow(/Select/);
    expect(planTokenRiotTokenBuy({ order, configuration, buyerAddress, validity, selectedPaymentUnit: paymentUnit }).priceAssets).toEqual([{ unit: paymentUnit, quantity: "100" }]);
    expect(planTokenRiotTokenBuy({ order, configuration, buyerAddress, validity, selectedPaymentUnit: paymentPolicy }).paymentUnit).toBe(paymentPolicy);
  });

  it("enforces native-buyer authority, positive price, lock and source shape", () => {
    for (const order of [native("41", 0n), rewrite(native(), 2, c(0, [validity.from - 1n, validity.until + 1n])), { ...native(), assets: [] }, { ...native(), assets: [{ unit: source.assets[0]!.unit, quantity: "2" }] }]) {
      expect(() => planTokenRiotTokenBuy({ order, configuration, buyerAddress, validity })).toThrow();
    }
    expect(() => planTokenRiotTokenBuy({ order: native(), configuration, buyerAddress: ownerAddress, validity })).toThrow(/own listing/);
  });

  it("accepts and cancels an existing bound offer's complete ADA and native Value", () => {
    const input = offer(), plan = planTokenRiotValueOffer({ ask: source, offer: input, configuration, walletAddress: ownerAddress, validity });
    expect(plan).toMatchObject({ price: 2_000_000n, priceAssets: input.assets, venueFeeLovelace: 1_000_000n, royaltyLovelace: 0n });
    expect(plan.outputs[0]).toMatchObject({ address: ownerAddress, lovelace: 2_000_000n, assets: input.assets });
    expect(plan.outputs[1]).toMatchObject({ address: buyerAddress, lovelace: BigInt(source.lovelace), assets: source.assets });
    expect(plan.spends.map(s => s.redeemer.index)).toEqual([7n, 4n]);
    const cancel = planTokenRiotCancelValueOffer({ order: input, walletAddress: buyerAddress });
    expect(cancel).toMatchObject({ kind: "cancelOffer", configurationRef: null, venueFeeLovelace: 0n });
    expect(cancel.outputs[0]).toMatchObject({ address: buyerAddress, lovelace: 2_000_000n, assets: input.assets });
  });

  it("rejects stale, wrong-owner and zero-flag fills while preserving owner cancellation", () => {
    const stale = rewrite(offer(), 1, c(0, [hexToBytes(source.txHash), BigInt(source.index + 1)]));
    for (const input of [stale, rewrite(offer(), 2, c(0, [0n])), { ...offer(), address: configuration.address }]) expect(() => planTokenRiotValueOffer({ ask: source, offer: input, configuration, walletAddress: ownerAddress, validity })).toThrow();
    expect(planTokenRiotCancelValueOffer({ order: stale, walletAddress: buyerAddress }).outputs[0]!.assets).toEqual(stale.assets);
    expect(() => planTokenRiotCancelValueOffer({ order: stale, walletAddress: ownerAddress })).toThrow(/owner/);
    expect(() => planTokenRiotValueOffer({ ask: source, offer: offer(), configuration, walletAddress: buyerAddress, validity })).toThrow(/signature/);
  });
});
