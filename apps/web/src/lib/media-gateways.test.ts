import { afterEach, describe, expect, it, vi } from "vitest";
import { markMediaGatewayFailure, mediaGatewayCandidates, MediaRequestScheduler } from "./media-gateways";

const cid = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ";
const pool = ["https://pool-one.example/ipfs/", "https://pool-two.example/ipfs/", "https://pool-three.example/ipfs/"];
afterEach(() => vi.useRealTimers());

describe("media gateway selection", () => {
  it("routes the same content consistently and preserves the encoded file path", () => {
    const source = `ipfs://${cid}/Art%20One/a.PNG`;
    const urls = mediaGatewayCandidates(source, pool, false);
    expect(urls).toHaveLength(3);
    expect(new Set(urls.map(url => new URL(url).origin)).size).toBe(3);
    expect(urls.every(url => url.endsWith(`${cid}/Art%20One/a.PNG`))).toBe(true);
    expect(mediaGatewayCandidates(`${pool[0]}${cid}/Art%20One/a.PNG`, pool, false)).toEqual(urls);
  });
  it("ignores malformed content and duplicate or unsafe gateway configuration", () => {
    expect(mediaGatewayCandidates("https://ordinary.example/image.png", pool)).toEqual([]);
    expect(mediaGatewayCandidates("ipfs://bad", pool)).toEqual([]);
    expect(mediaGatewayCandidates(`ipfs://${cid}`, [pool[0], pool[0], "http://unsafe.example/ipfs/", "https://127.0.0.1/ipfs/"])).toEqual([`${pool[0]}${cid}`]);
    expect(mediaGatewayCandidates(`ipfs://${cid}`, ["https://pool-one.example/invalid/", pool[0]])).toEqual([`${pool[0]}${cid}`]);
  });
  it("moves a failed provider behind healthy providers for sixty seconds", () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date("2026-10-16T00:00:00Z"));
    const source = `ipfs://${cid}`;
    const original = mediaGatewayCandidates(source, pool, false);
    markMediaGatewayFailure(original[0]);
    expect(mediaGatewayCandidates(source, pool)[0]).toBe(original[1]);
    vi.advanceTimersByTime(60_000);
    expect(mediaGatewayCandidates(source, pool)).toEqual(original);
  });
});

describe("media request scheduler", () => {
  it("rechecks queued candidates when capacity is granted and settles an empty set", () => {
    const scheduler = new MediaRequestScheduler();
    const blockers = Array.from({ length: 6 }, () => scheduler.observe("https://busy.example/a"));
    let candidates = ["https://old.example/a"];
    const selected: string[] = [];
    scheduler.schedule(candidates[0], 2, (release, source) => { selected.push(source); release(); }, () => candidates);
    candidates = ["https://new.example/a"];
    blockers[0]();
    expect(selected).toEqual(["https://new.example/a"]);
    const empty = vi.fn();
    scheduler.schedule("https://old.example/a", 2, empty, () => []);
    expect(empty).toHaveBeenCalledWith(expect.any(Function), "");
    blockers.forEach(release => release());
    expect(empty).toHaveBeenCalledTimes(1);
  });
  it("limits global work to six, including a single-provider pool", () => {
    const scheduler = new MediaRequestScheduler();
    const started: number[] = [];
    const releases: (() => void)[] = [];
    const cancellations = Array.from({ length: 8 }, (_, index) => scheduler.schedule("https://single.example/a", 1, release => { started.push(index); releases.push(release); }));
    expect(started).toEqual([0, 1, 2, 3, 4, 5]);
    releases[0]();
    expect(started).toEqual([0, 1, 2, 3, 4, 5, 6]);
    cancellations[7]();
    releases[1]();
    expect(started).not.toContain(7);
    cancellations.forEach(cancel => cancel());
  });
  it("limits each provider to three and lets another provider use spare slots", () => {
    const scheduler = new MediaRequestScheduler();
    const started: string[] = [];
    const releases: (() => void)[] = [];
    const cancellations: (() => void)[] = [];
    for (const host of ["a", "b", "c"]) for (let i = 0; i < 4; i++) cancellations.push(scheduler.schedule(`https://${host}.example/a`, 3, release => { started.push(host); releases.push(release); }));
    expect(started).toEqual(["a", "a", "a", "b", "b", "b"]);
    releases[0]();
    expect(started.filter(host => host === "a")).toHaveLength(4);
    releases[1]();
    releases[2]();
    expect(started).toContain("c");
    cancellations.forEach(cancel => cancel());
  });
  it("counts the already downloading SSR hero and releases cancellation exactly once", () => {
    const scheduler = new MediaRequestScheduler();
    const hero = scheduler.observe("https://hero.example/a");
    const starts = vi.fn();
    const cancellations = Array.from({ length: 6 }, () => scheduler.schedule("https://other.example/a", 1, starts));
    expect(starts).toHaveBeenCalledTimes(5);
    hero(); hero();
    expect(starts).toHaveBeenCalledTimes(6);
    cancellations.forEach(cancel => cancel());
  });
});
