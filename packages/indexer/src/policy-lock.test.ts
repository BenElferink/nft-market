import { describe, expect, it } from "vitest";
import { policyLockedFromScript } from "./policy-lock.ts";

const tip = 198_000_000;

describe("policyLockedFromScript", () => {
  it("locks a timelock once the before slot has passed", () => {
    const script = {
      type: "all",
      scripts: [
        { type: "before", slot: 59_578_710 },
        { type: "sig", keyHash: "55fe923f" },
      ],
    };
    expect(policyLockedFromScript(script, tip)).toBe(true);
    expect(policyLockedFromScript(script, 1_000)).toBe(false);
  });

  it("leaves a signature policy open and an unknown script unset", () => {
    expect(policyLockedFromScript({ type: "sig", keyHash: "aa" }, tip)).toBe(false);
    expect(policyLockedFromScript({ type: "plutus", script: "aa" }, tip)).toBe(null);
    expect(policyLockedFromScript(null, tip)).toBe(null);
  });

  it("requires every branch of any and the threshold of atLeast", () => {
    const open = {
      type: "any",
      scripts: [
        { type: "before", slot: 10 },
        { type: "sig", keyHash: "aa" },
      ],
    };
    expect(policyLockedFromScript(open, tip)).toBe(false);
    const locked = {
      type: "atLeast",
      required: 2,
      scripts: [
        { type: "before", slot: 10 },
        { type: "sig", keyHash: "aa" },
      ],
    };
    expect(policyLockedFromScript(locked, tip)).toBe(true);
  });
});
