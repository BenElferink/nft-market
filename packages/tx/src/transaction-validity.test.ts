import { Time, mainnet, preprod, preview } from "@evolution-sdk/evolution";
import { describe, expect, it } from "vitest";
import { transactionValidityDeadline } from "./transaction-validity.ts";
import { tokenRiotOutsideTimeLock } from "./tokenriot-market.ts";

const now = BigInt(Date.parse("2026-10-23T02:03:04.875Z"));
const iso = (time: bigint) => new Date(Number(time)).toISOString();
const currentSlot = Time.unixTimeToSlot(now, mainnet.slotConfig);
const quote = { network: "mainnet", expiresAt: iso(now + 300_000n), expiresAtSlot: (currentSlot + 300n).toString() };

describe("transaction quote deadlines", () => {
  it.each([["mainnet", mainnet], ["preprod", preprod], ["preview", preview]] as const)("uses the %s slot configuration and an independently older provider tip", (network, chain) => {
    const providerTip = Time.unixTimeToSlot(now, chain.slotConfig) - 1n;
    const bound = { ...quote, network, expiresAtSlot: (providerTip + 300n).toString() };
    const deadline = transactionValidityDeadline(now, bound, network);
    expect(deadline).toBe(Time.slotToUnixTime(providerTip + 300n, chain.slotConfig));
    expect(deadline).toBeLessThan(BigInt(Date.parse(bound.expiresAt)) - 1000n);
    expect(Time.unixTimeToSlot(deadline, chain.slotConfig)).toBe(providerTip + 300n);
  });
  it("retains the earlier wall expiry and the ordinary five-minute construction limit", () => {
    const earlierWall = { ...quote, expiresAt: iso(now + 25_250n) };
    expect(transactionValidityDeadline(now, earlierWall, "mainnet")).toBe(now + 25_250n);
    expect(transactionValidityDeadline(now, { ...quote, expiresAt: iso(now + 600_000n), expiresAtSlot: (currentSlot + 600n).toString() }, "mainnet")).toBe(now + 300_000n);
    expect(transactionValidityDeadline(now)).toBe(now + 300_000n);
  });
  it("rejects an expired slot even when wall expiry remains valid, and rejects an independently expired wall deadline", () => {
    for (const expiresAtSlot of [(currentSlot - 1n).toString(), currentSlot.toString()]) expect(() => transactionValidityDeadline(now, { ...quote, expiresAtSlot }, "mainnet")).toThrow(/expired/);
    expect(() => transactionValidityDeadline(now, { ...quote, expiresAt: iso(now) }, "mainnet")).toThrow(/expired/);
  });
  it("rejects unknown or mismatched quote networks before applying any slot epoch", () => {
    expect(() => transactionValidityDeadline(now, { ...quote, network: "other" })).toThrow(/network/);
    expect(() => transactionValidityDeadline(now, quote, "preview")).toThrow(/network/);
    expect(() => transactionValidityDeadline(now, { ...quote, network: "preview" }, "preprod")).toThrow(/network/);
  });
  it.each([{ expiresAt: "invalid" }, { expiresAtSlot: "0" }, { expiresAtSlot: "01" }, { expiresAtSlot: "1.5" }, { expiresAtSlot: "18446744073709551616" }])("rejects malformed expiry %j", patch => {
    expect(() => transactionValidityDeadline(now, { ...quote, ...patch }, "mainnet")).toThrow(/expiry/);
  });
  it("preserves Token Riot's exact before-lock boundary with the shortened quote interval", () => {
    const deadline = transactionValidityDeadline(now, { ...quote, expiresAtSlot: (currentSlot + 299n).toString() }, "mainnet");
    const validity = { from: now / 1000n * 1000n, until: deadline / 1000n * 1000n };
    expect(tokenRiotOutsideTimeLock({ start: validity.until, end: validity.until + 60_000n }, validity)).toBe(true);
    expect(tokenRiotOutsideTimeLock({ start: validity.until - 1n, end: validity.until + 60_000n }, validity)).toBe(false);
  });
});
