import { afterEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, renderHook, waitFor } from "@testing-library/react";
import { feedSignature, latestByKey, offsetFromCursor, useDeskFeed } from "./use-desk-feed";

afterEach(cleanup);

type Row = { id: string; hidden?: boolean };
const rows = (from: number, count: number): Row[] => Array.from({ length: count }, (_, i) => ({ id: `r${from + i}` }));
const key = (row: Row) => row.id;

function setup(over: Partial<Parameters<typeof useDeskFeed<Row>>[0]> = {}) {
  const fetchPage = vi.fn(async (offset: number, limit: number) => ({ items: rows(offset, limit), hasMore: offset + limit < 100 }));
  const hook = renderHook((props: { queryKey: string }) => useDeskFeed<Row>({
    infinite: true, queryKey: props.queryKey, seedKey: "default", seed: rows(0, 48), seedHasMore: true, local: [],
    fetchPage, getKey: key, label: "Results", ...over,
  }), { initialProps: { queryKey: "default" } });
  return { fetchPage, ...hook };
}

describe("offsetFromCursor", () => {
  it("reads the offset a page ended at and treats anything else as the start", () => {
    expect(offsetFromCursor(undefined)).toBe(0);
    expect(offsetFromCursor("48")).toBe(48);
    expect(offsetFromCursor("-3")).toBe(0);
    expect(offsetFromCursor("abc")).toBe(0);
  });
});

describe("feedSignature", () => {
  it("is short, stable and sensitive to the whole text", () => {
    const long = Array.from({ length: 5000 }, (_, i) => `unit${i}`).join("|");
    expect(feedSignature(long)).toBe(feedSignature(long));
    expect(feedSignature(long).length).toBeLessThan(20);
    expect(feedSignature(long)).not.toBe(feedSignature(long.replace("unit2500", "unit2501")));
  });
});

describe("latestByKey", () => {
  it("answers a row with its refreshed copy, and an unknown row as it is", () => {
    const stale = { id: "a", price: 1 };
    const current = latestByKey([{ id: "a", price: 2 }], (row: { id: string; price: number }) => row.id);
    expect(current(stale)).toEqual({ id: "a", price: 2 });
    const other = { id: "b", price: 3 };
    expect(current(other)).toBe(other);
  });
});

describe("useDeskFeed", () => {
  it("keeps a filtered list's key when the server's first page changes", async () => {
    const hook = renderHook((props: { seed: Row[] }) => useDeskFeed<Row>({
      infinite: true, queryKey: "filtered", seedKey: "default", seed: props.seed, seedHasMore: true, local: [],
      fetchPage: async (offset, limit) => ({ items: rows(offset, limit), hasMore: false }), getKey: key, label: "Results",
    }), { initialProps: { seed: rows(0, 48) } });
    await waitFor(() => expect(hook.result.current.count).toBe(48));
    const first = hook.result.current.key;
    hook.rerender({ seed: rows(100, 48) });
    expect(hook.result.current.key).toBe(first);
  });

  it("renders the server's rows on the first pass, without reading them again", () => {
    const { result, fetchPage } = setup();
    expect(result.current.loaded).toBe(true);
    expect(result.current.count).toBe(48);
    expect(fetchPage).not.toHaveBeenCalled();
  });

  it("renders a local list on the first pass", () => {
    const hook = renderHook(() => useDeskFeed<Row>({ infinite: false, queryKey: "local", seedKey: "", seed: [], seedHasMore: false, local: rows(0, 5), getKey: key, label: "Results" }));
    expect(hook.result.current.loaded).toBe(true);
    expect(hook.result.current.count).toBe(5);
  });

  it("answers the first page from the server seed, then continues by offset", async () => {
    const { result, fetchPage } = setup();
    await waitFor(() => expect(result.current.count).toBe(48));
    expect(fetchPage).not.toHaveBeenCalled();
    expect(result.current.store.getState().nextCursor).toBe("48");
    act(() => result.current.loadMore());
    await waitFor(() => expect(result.current.count).toBe(96));
    expect(fetchPage).toHaveBeenCalledWith(48, 48, expect.any(AbortSignal));
  });

  it("reads a changed filter from the desk instead of the seed", async () => {
    const { result, rerender, fetchPage } = setup();
    await waitFor(() => expect(result.current.count).toBe(48));
    rerender({ queryKey: "filtered" });
    await waitFor(() => expect(fetchPage).toHaveBeenCalledWith(0, 48, expect.any(AbortSignal)));
    // Returning to the default filters needs a fresh read too: the seed answers the first mount only.
    rerender({ queryKey: "default" });
    await waitFor(() => expect(fetchPage).toHaveBeenCalledTimes(2));
  });

  it("takes a new server seed after the first one was empty", async () => {
    const fetchPage = vi.fn(async () => ({ items: [] as Row[], hasMore: false }));
    const { result, rerender } = renderHook((props: { seed: Row[] }) => useDeskFeed<Row>({
      infinite: true, queryKey: "default", seedKey: "default", seed: props.seed, seedHasMore: props.seed.length > 0, local: [],
      fetchPage, getKey: key, label: "Results",
    }), { initialProps: { seed: [] as Row[] } });
    await waitFor(() => expect(result.current.ended).toBe("exhausted"));
    rerender({ seed: rows(0, 48) });
    await waitFor(() => expect(result.current.count).toBe(48));
    expect(fetchPage).not.toHaveBeenCalled();
  });

  it("advances the cursor over rows that select drops", async () => {
    const { result } = setup({ select: items => items.filter(row => row.id !== "r1"), seedHasMore: true });
    await waitFor(() => expect(result.current.count).toBe(47));
    expect(result.current.store.getState().nextCursor).toBe("48");
  });

  it("ends when the desk has no more rows", async () => {
    const { result } = setup({ seed: rows(0, 3), seedHasMore: false });
    await waitFor(() => expect(result.current.count).toBe(3));
    expect(result.current.ended).toBe("exhausted");
  });

  it("serves a list that is not paged as one page", async () => {
    const { result } = setup({ infinite: false, local: rows(0, 5) });
    await waitFor(() => expect(result.current.count).toBe(5));
    expect(result.current.ended).toBe("exhausted");
  });

  it("starts a new list when a local list changes in the middle, and only then", async () => {
    const hook = renderHook((props: { local: Row[]; signature: string }) => useDeskFeed<Row>({
      infinite: false, queryKey: "wallet", seedKey: "", seed: [], seedHasMore: false, local: props.local, localSignature: props.signature,
      getKey: key, label: "Assets",
    }), { initialProps: { local: rows(0, 5), signature: "a" } });
    await waitFor(() => expect(hook.result.current.count).toBe(5));
    const first = hook.result.current.key;
    // A new array with the same signature is the same list.
    hook.rerender({ local: rows(0, 5), signature: "a" });
    expect(hook.result.current.key).toBe(first);
    hook.rerender({ local: [{ id: "r0" }, { id: "x" }, ...rows(2, 3)], signature: "b" });
    expect(hook.result.current.key).not.toBe(first);
    await waitFor(() => expect(hook.result.current.getItemKey(1)).toBe("x"));
  });

  it("surfaces a failed first read as an error, not an empty list", async () => {
    const { result } = setup({ seedKey: "not-the-default", fetchPage: async () => { throw new Error("down"); } });
    await waitFor(() => expect(result.current.error).toMatch(/could not be loaded/i));
    expect(result.current.loaded).toBe(false);
  });
});
