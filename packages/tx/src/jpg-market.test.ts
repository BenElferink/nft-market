import { Address, Assets, Data, DatumHash, KeyHash, ScriptHash } from "@evolution-sdk/evolution";
import { describe, expect, it } from "vitest";
import deployments from "../test-fixtures/jpg-deployments.json";
import { hexToBytes, bytesToHex } from "./hex.ts";
import { addressFromPaymentStake } from "./scripts.ts";
import { addressFromPlutus, plutusAddress, parseJpgDatum, parseJpgExpectedValue, classifyJpgOrder, jpgExpectedValueSatisfied, jpgPayoutTag, jpgRedeemer } from "./jpg-market.ts";
import { authenticateDatum } from "./datum-witness.ts";
import { historicalJpgData, historicalJpgPreimage } from "../test-fixtures/jpg-historical.ts";
const c = (index: number, fields: Data.Data[]) => new Data.Constr({ index: BigInt(index), fields });
const owner = "11".repeat(28), policy = "ab".repeat(28), name = "41";
const address = addressFromPaymentStake(owner, "22".repeat(28), "mainnet");
function expected(wildcard: bigint, exact: Map<Data.Data, Data.Data>) { return new Map<Data.Data, Data.Data>([[hexToBytes(policy), c(0, [wildcard, exact])]]); }
describe("pinned JPG ABIs and settlement semantics", () => {
  it("authenticates historical v3 datum witnesses against recorded mainnet hashes", () => {
    for (const witness of deployments.profiles[1]!.historicalWitnesses) {
      const data = historicalJpgData(witness.datum.value);
      expect(DatumHash.toHex(Data.toDatumHash(data))).toBe(witness.datum.hash);
      expect(parseJpgDatum(data, "jpg-v3-ask", "mainnet")).not.toBeNull();
    }
  });
  it("authenticates recorded v2 datum preimages and decodes their ExpectedValue maps", () => {
    for (const witness of deployments.profiles[0]!.historicalWitnesses) {
      const { data, cbor } = historicalJpgPreimage(witness.datum);
      expect(authenticateDatum(cbor, witness.datum.hash).cbor).toBe(cbor);
      expect(parseJpgDatum(data, "jpg-v2-swap", "mainnet")).not.toBeNull();
    }
  });
  it("matches the independently recorded successful mainnet output-reference tag", () => {
    expect(bytesToHex(jpgPayoutTag({ txHash: "8ba3010362bb915c867e3cee766834971c7f7f86b6401a11ca542503729716e8", index: 0 }))).toBe("0eec3cd5c16b55cbd6871169f85f7eb45ffd75ad5c5fdf33c3d5f83e51d25f9e");
    expect(jpgRedeemer.buy("jpg-v2-swap", 0).index).toBe(1n);
    expect(jpgRedeemer.cancel("jpg-v3-ask").index).toBe(1n);
    expect(jpgRedeemer.buy("jpg-v3-ask", 5).fields).toEqual([5n]);
  });
  it("preserves script staking credentials instead of coercing full payout addresses to key stakes", () => {
    const full = Address.toBech32(new Address.Address({ networkId: 1, paymentCredential: KeyHash.fromHex(owner), stakingCredential: ScriptHash.fromHex("33".repeat(28)) }));
    expect(addressFromPlutus(plutusAddress(full), "mainnet")).toBe(full);
    const pointer = addressFromPlutus(c(0, [c(0, [hexToBytes(owner)]), c(0, [c(1, [0n, 0n, 0n])])]), "mainnet");
    expect(pointer).not.toBeNull();
    expect(Address.fromBech32(pointer!).pointer).toEqual({ slot: 0, txIndex: 0, certIndex: 0 });
  });
  it("deducts exact quantities before satisfying a collection wildcard", () => {
    const parsed = parseJpgExpectedValue(expected(1n, new Map([[hexToBytes(name), 1n]])))!;
    expect(jpgExpectedValueSatisfied(parsed, Assets.fromHexStrings(policy, name, 1n, 0n))).toBe(false);
    expect(jpgExpectedValueSatisfied(parsed, Assets.fromHexStrings(policy, name, 2n, 0n))).toBe(true);
    expect(jpgExpectedValueSatisfied(parsed, Assets.merge(Assets.fromHexStrings(policy, name, 1n, 0n), Assets.fromHexStrings(policy, "42", 1n, 0n)))).toBe(true);
  });
  it("rejects duplicated semantic policy/token keys, negative wildcards and plain Value tuples", () => {
    expect(parseJpgExpectedValue(expected(-1n, new Map()))).toBeNull();
    expect(parseJpgExpectedValue(expected(0n, new Map([[hexToBytes(name), 1n], [hexToBytes(name), 1n]])))).toBeNull();
    expect(parseJpgExpectedValue(new Map([[hexToBytes(policy), new Map([[hexToBytes(name), 1n]])]]))).toBeNull();
    expect(parseJpgExpectedValue(new Map([[hexToBytes(policy), c(0, [1n, new Map()])], [hexToBytes(policy), c(0, [1n, new Map()])]]))).toBeNull();
  });
  it("classifies empty-name NFTs exactly and rejects ambiguous bundles", () => {
    const raw = c(0, [[c(0, [plutusAddress(address), 49_000_000n])], hexToBytes(owner)]), parsed = parseJpgDatum(raw, "jpg-v3-ask", "mainnet")!;
    const ask = classifyJpgOrder(parsed, Assets.fromHexStrings(policy, "", 1n, 2_000_000n));
    expect(ask).toMatchObject({ kind: "ask", unit: policy, price: 50_000_000n });
    expect(classifyJpgOrder(parsed, Assets.merge(Assets.fromHexStrings(policy, name, 1n, 2_000_000n), Assets.fromHexStrings(policy, "42", 1n, 0n)))).toBeNull();
  });
});
