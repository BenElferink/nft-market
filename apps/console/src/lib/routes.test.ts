import { describe, expect, it } from "vitest";
import { navigate } from "@/lib/navigate";
import {
  consoleHref,
  errorsPath,
  marketApiPath,
  parseRoute,
  policiesPath,
  policyApiPath,
  policyHref,
  seriesPath,
} from "@/lib/routes";

describe("console routes", () => {
  it("parses the static and drill-down paths", () => {
    expect(parseRoute("/", "?range=24h")).toEqual({ name: "cluster", range: "24h" });
    expect(parseRoute("/", "")).toEqual({ name: "cluster", range: "1h" });
    expect(parseRoute("/login/", "")).toEqual({ name: "login" });
    expect(parseRoute("/indexers/", "")).toEqual({ name: "indexers" });
    expect(parseRoute("/indexers/chain/policies/ff00aa/", "")).toEqual({ name: "policy", policy: "ff00aa" });
    expect(parseRoute("/indexers/market/addr1abc/", "")).toEqual({ name: "market", address: "addr1abc" });
    expect(parseRoute("/errors/", "?pipeline=asset&state=parked")).toEqual({
      name: "errors",
      pipeline: "asset",
      state: "parked",
    });
  });

  it("builds encoded API paths and refuses traversal", () => {
    expect(seriesPath("7d")).toBe("/api/cluster/series?range=7d");
    expect(policiesPath(null)).toBe("/api/indexers/chain/policies");
    expect(policiesPath("a b")).toBe("/api/indexers/chain/policies?cursor=a%20b");
    expect(policyApiPath("ff00")).toBe("/api/indexers/chain/policies/ff00");
    expect(policyHref("ff00")).toBe("/indexers/chain/policies/ff00/");
    expect(marketApiPath("addr_1")).toBe("/api/indexers/market/addresses/addr_1");
    expect(policyApiPath("../secret")).toBeNull();
    expect(marketApiPath("a/b")).toBeNull();
    expect(errorsPath("", "")).toBe("/api/indexers/errors");
    expect(errorsPath("asset", "parked")).toBe("/api/indexers/errors?pipeline=asset&state=parked");
    expect(consoleHref("/errors", { pipeline: "", state: "retryable" })).toBe("/errors/?state=retryable");
  });

  it("keeps history navigation on this origin", () => {
    window.history.replaceState(null, "", "/");
    navigate("https://evil.example/steal");
    navigate("//evil.example/steal");
    expect(window.location.pathname).toBe("/");
    navigate("/indexers/chain/policies/ff00/");
    expect(window.location.pathname).toBe("/indexers/chain/policies/ff00/");
  });
});
