import { describe, expect, it } from "vitest";
import { SERVICE_ADDRESS, VENUE_ADDRESSES, type MarketOrderManifest } from "@aggro/types";
import { assertMarketOrderManifest, canonicalMarketOrderId, marketOrderAssets, marketRawQuantity, resolveMarketOrderPayments, splitMarketOrderPayment, MARKET_AGGREGATE_MAX } from "./market-order-manifest.ts";
import { Assets } from "@evolution-sdk/evolution";

const policy = "aa".repeat(28), other = "bb".repeat(28), offered = "cc".repeat(28) + "01";
function fixture(): MarketOrderManifest {
  const ref = { txHash: "11".repeat(32), index: 0 };
  return {
    version: 1, orderId: canonicalMarketOrderId("jpg-v2-swap", ref), network: "mainnet", profile: "jpg-v2-swap",
    source: { ref, address: VENUE_ADDRESSES["jpg-v2"], datumHash: "22".repeat(32), value: { lovelace: "3000000", assets: [{ unit: offered, quantity: "2" }] } },
    makerAuthority: "33".repeat(28), refundAddress: SERVICE_ADDRESS, offered: [{ unit: offered, quantity: "2" }],
    obligations: [
      { payoutIndex: 0, address: SERVICE_ADDRESS, exact: { lovelace: "10000000", assets: [{ unit: policy, quantity: "2" }] }, wildcards: [{ policyId: policy, quantity: "3" }] },
      { payoutIndex: 1, address: SERVICE_ADDRESS, exact: { lovelace: "0" }, wildcards: [{ policyId: other, quantity: "4" }] },
    ],
  };
}
const selections = () => [{ payoutIndex: 0, policyId: policy, assets: [{ unit: policy, quantity: "3" }] }, { payoutIndex: 1, policyId: other, assets: [{ unit: other + "00", quantity: "1" }, { unit: other + "ff", quantity: "3" }] }];

describe("complete market order manifests", () => {
  it("keeps one source identity and adds exact plus explicit wildcard quantities per recipient", () => {
    const order = fixture(), before = structuredClone(order);
    const payouts = resolveMarketOrderPayments(order, selections());
    expect(payouts).toEqual([
      { payoutIndex: 0, address: SERVICE_ADDRESS, value: { lovelace: "10000000", assets: [{ unit: policy, quantity: "5" }] } },
      { payoutIndex: 1, address: SERVICE_ADDRESS, value: { lovelace: "0", assets: [{ unit: other + "00", quantity: "1" }, { unit: other + "ff", quantity: "3" }] } },
    ]);
    payouts[0]!.value.assets![0]!.quantity = "100";
    expect(order).toEqual(before);
  });
  it("requires every explicit selection and rejects unrelated, repeated or underfunded policy choices", () => {
    expect(() => resolveMarketOrderPayments(fixture())).toThrow(/explicit/);
    expect(() => resolveMarketOrderPayments(fixture(), [selections()[0]!])).toThrow(/explicit/);
    expect(() => resolveMarketOrderPayments(fixture(), [...selections(), selections()[0]!])).toThrow(/unique/);
    const wrongPolicy = selections(); wrongPolicy[0]!.assets[0]!.unit = other;
    expect(() => resolveMarketOrderPayments(fixture(), wrongPolicy)).toThrow(/policy/);
    const reusedExact = selections(); reusedExact[0]!.assets[0]!.quantity = "1";
    expect(() => resolveMarketOrderPayments(fixture(), reusedExact)).toThrow(/quantity/);
  });
  it("partitions every raw source quantity and excludes maker refunds from received assets", () => {
    const order = fixture();
    order.sourceAllocations = [
      { role: "taker", address: SERVICE_ADDRESS, value: { lovelace: "0", assets: order.offered } },
      { role: "maker", address: SERVICE_ADDRESS, value: { lovelace: "3000000" } },
    ];
    expect(() => assertMarketOrderManifest(order)).not.toThrow();
    order.sourceAllocations[1]!.value.lovelace = "2999999";
    expect(() => assertMarketOrderManifest(order)).toThrow(/partition/);
    order.sourceAllocations[1]!.value.lovelace = "3000000";
    order.offered = [{ unit: offered, quantity: "1" }];
    expect(() => assertMarketOrderManifest(order)).toThrow(/partition/);
  });
  it("keeps exact aggregate totals and splits them into Word64 physical outputs", () => {
    const order = fixture(), choices = selections();
    order.obligations[0]!.exact.assets![0]!.quantity = "18446744073709551612";
    const paid = resolveMarketOrderPayments(order, choices)[0]!.value;
    expect(paid.assets![0]!.quantity).toBe("18446744073709551615");
    expect(Assets.getByUnit(marketOrderAssets(paid), policy)).toBe(18446744073709551615n);
    order.obligations[0]!.exact.assets![0]!.quantity = "18446744073709551613";
    const aggregate = resolveMarketOrderPayments(order, choices)[0]!;
    expect(aggregate.value.assets![0]!.quantity).toBe("18446744073709551616");
    expect(() => marketOrderAssets(aggregate.value)).toThrow(/range/);
    const chunks = splitMarketOrderPayment(aggregate);
    expect(chunks.map(p => p.value.assets![0]!.quantity)).toEqual(["18446744073709551615", "1"]);
    expect(chunks.map(p => p.value.lovelace)).toEqual(["10000000", "0"]);
    order.obligations[0]!.exact.assets![0]!.quantity = MARKET_AGGREGATE_MAX.toString();
    expect(() => resolveMarketOrderPayments(order, choices)).toThrow(/aggregate/);
    order.obligations[0]!.exact.lovelace = "18446744073709551616";
    expect(() => assertMarketOrderManifest(order)).toThrow(/range/);
  });
  it("keeps an explicit wallet delivery deficit separate from protocol source transfers", () => {
    const order = fixture();
    order.sourceAllocations = [
      { role: "protocol", address: SERVICE_ADDRESS, value: { lovelace: "0", assets: order.offered } },
      { role: "maker", address: SERVICE_ADDRESS, value: { lovelace: "3000000" } },
    ];
    order.walletFunding = [{ address: SERVICE_ADDRESS, value: { lovelace: "0", assets: structuredClone(order.offered) } }];
    expect(() => assertMarketOrderManifest(order)).not.toThrow();
    order.walletFunding[0]!.value.assets![0]!.quantity = "1";
    expect(() => assertMarketOrderManifest(order)).toThrow(/partition/);
    order.walletFunding[0]!.value.assets![0]!.quantity = "2";
    order.walletFunding[0]!.value.lovelace = "1";
    expect(() => assertMarketOrderManifest(order)).toThrow(/supplementation/);
    order.walletFunding[0]!.value.lovelace = "0";
    order.sourceAllocations = undefined;
    expect(() => assertMarketOrderManifest(order)).toThrow(/complete source/);
  });
  it.each(["01", "-1", "1.1", "1e2", "18446744073709551616", ""])("rejects non-ledger raw quantity %s", value => {
    expect(() => marketRawQuantity(value)).toThrow();
  });
  it("rejects duplicate source units and wrong deployment, network or payout positions", () => {
    const duplicate = fixture(); duplicate.source.value.assets!.push({ ...duplicate.source.value.assets![0]! });
    expect(() => assertMarketOrderManifest(duplicate)).toThrow(/unique/);
    const wrong = fixture(); wrong.source.address = SERVICE_ADDRESS;
    expect(() => assertMarketOrderManifest(wrong)).toThrow(/deployment/);
    wrong.source.address = VENUE_ADDRESSES["jpg-v2"]; wrong.network = "preview";
    expect(() => assertMarketOrderManifest(wrong)).toThrow(/identity/);
    const position = fixture(); position.obligations[1]!.payoutIndex = 0;
    expect(() => assertMarketOrderManifest(position)).toThrow(/indexed/);
  });
});
