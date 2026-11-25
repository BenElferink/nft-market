import { describe, expect, it, vi } from "vitest";
import { APIError } from "@aggro/api";

const mocks = vi.hoisted(() => ({ collection: vi.fn(), desk: vi.fn(), activity: vi.fn() }));
vi.mock("react", async (original) => ({ ...(await original<typeof import("react")>()), cache: <T,>(fn: T) => fn }));
vi.mock("./catalog-loaders", () => ({
  loadCollectionByPolicy: mocks.collection, loadCollectionDesk: mocks.desk, loadCollectionActivity: mocks.activity,
}));
import { loadCollectionActivityPart, loadCollectionDeskPart, loadCollectionHead } from "./collection-desk-loader";

describe("collection page loaders", () => {
  const policy = "a".repeat(56);
  it("maps an unknown id (404, or 400 for a malformed one) to not found and everything else to an error", async () => {
    mocks.collection.mockRejectedValueOnce(new APIError(404, "missing"));
    await expect(loadCollectionHead(policy, "cardano")).resolves.toBeUndefined();
    mocks.collection.mockRejectedValueOnce(new APIError(400, "Invalid policy ID."));
    await expect(loadCollectionHead(policy, "cardano")).resolves.toBeUndefined();
    mocks.collection.mockRejectedValueOnce(new APIError(503, "down"));
    await expect(loadCollectionHead(policy, "cardano")).rejects.toThrow("down");
    mocks.collection.mockRejectedValueOnce(new TypeError("fetch failed"));
    await expect(loadCollectionHead(policy, "cardano")).rejects.toThrow("fetch failed");
  });
  it("answers a malformed policy id without asking the API", async () => {
    mocks.collection.mockClear();
    await expect(loadCollectionHead("deadbeef", "cardano")).resolves.toBeUndefined();
    await expect(loadCollectionHead(policy.toUpperCase(), "cardano")).resolves.toBeUndefined();
    expect(mocks.collection).not.toHaveBeenCalled();
  });
  it("settles a failed desk or activity read instead of rejecting", async () => {
    mocks.desk.mockRejectedValue(new APIError(503, "timeout"));
    mocks.activity.mockRejectedValue(new Error("boom"));
    await expect(loadCollectionDeskPart("p", "cardano")).resolves.toEqual({ ok: false });
    await expect(loadCollectionActivityPart("p", "cardano")).resolves.toEqual({ ok: false });
    mocks.desk.mockResolvedValue({ listings: [] });
    await expect(loadCollectionDeskPart("p", "cardano")).resolves.toEqual({ ok: true, data: { listings: [] } });
  });
});
