import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { clearFeedState, consumeHistoryTraversal, feedRestoreKey, loadFeedState, resetScrollRestoreForTests, saveFeedState } from "./scroll-restore";
import type { FeedSnapshot } from "./use-feed-pages";

const snapshot: FeedSnapshot = { version: 1, queryKey: "all:all", pages: [{ cursor: null, keys: ["a", "b"], measuredHeight: 800 }], nextCursor: "c1", endReason: null, autoLoaded: 1 };

beforeEach(() => { sessionStorage.clear(); resetScrollRestoreForTests(); });
afterEach(() => sessionStorage.clear());

describe("scroll restore", () => {
  it("keys by route and sorted, non-empty filters", () => {
    expect(feedRestoreKey("/", { venue: undefined, chain: "all" })).toBe("/?chain=all");
    expect(feedRestoreKey("/", { venue: "aggro", chain: "cardano" })).toBe("/?chain=cardano&venue=aggro");
  });

  it("round-trips a snapshot and rounded scroll offset", () => {
    saveFeedState("/?chain=all", snapshot, 1234.6);
    const saved = loadFeedState("/?chain=all");
    expect(saved?.scrollY).toBe(1235);
    expect(saved?.snapshot).toEqual(snapshot);
    expect(loadFeedState("/?chain=midnight")).toBeNull();
  });

  it("ignores empty snapshots, corrupt entries and wrong versions", () => {
    saveFeedState("k", null, 10);
    expect(loadFeedState("k")).toBeNull();
    sessionStorage.setItem("aggro:feed:k", "{not json");
    expect(loadFeedState("k")).toBeNull();
    sessionStorage.setItem("aggro:feed:k", JSON.stringify({ version: 9, key: "k", scrollY: 1, snapshot }));
    expect(loadFeedState("k")).toBeNull();
  });

  it("clears a saved state", () => {
    saveFeedState("k", snapshot, 5);
    clearFeedState("k");
    expect(loadFeedState("k")).toBeNull();
  });

  it("treats mounts right after popstate as a traversal, and later ones as new navigations", () => {
    vi.useFakeTimers();
    try {
      // The initial document load is checked first; later mounts are new navigations unless popstate fired.
      expect(consumeHistoryTraversal()).toBe(false);
      window.dispatchEvent(new PopStateEvent("popstate"));
      expect(consumeHistoryTraversal()).toBe(true);
      // A second mount for the same traversal (loading boundary, then page) still restores.
      expect(consumeHistoryTraversal()).toBe(true);
      vi.advanceTimersByTime(5000);
      expect(consumeHistoryTraversal()).toBe(false);
    } finally { vi.useRealTimers(); }
  });
});
