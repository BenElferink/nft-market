import { describe, expect, it, vi } from "vitest";
import { APIError } from "@aggro/api";

const mocks = vi.hoisted(() => ({ collection: vi.fn(), desk: vi.fn(), activity: vi.fn() }));
vi.mock("react", async (original) => ({ ...(await original<typeof import("react")>()), cache: <T,>(fn: T) => fn }));
vi.mock("./catalog-loaders", () => ({
  loadCollectionByPolicy: mocks.collection, loadCollectionDesk: mocks.desk, loadCollectionActivity: mocks.activity,
}));
import { loadCollectionActivityPart, loadCollectionDeskPart, loadCollectionHead } from "./collection-desk-loader";

describe("collection page loaders", () => {
  it("maps only a 404 to not found", async () => {
    mocks.collection.mockRejectedValueOnce(new APIError(404, "missing"));
    await expect(loadCollectionHead("p", "cardano")).resolves.toBeUndefined();
    mocks.collection.mockRejectedValueOnce(new APIError(503, "down"));
    await expect(loadCollectionHead("p", "cardano")).rejects.toThrow("down");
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
