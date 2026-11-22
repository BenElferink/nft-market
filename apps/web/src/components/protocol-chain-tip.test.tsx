import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { act, cleanup, render, screen } from "@testing-library/react";
import type { ProtocolTip } from "@/lib/protocol";
import { ChainTip } from "./protocol-chain-tip";

const io = vi.hoisted(() => ({ read: vi.fn() }));
vi.mock("@/lib/public-api", () => ({ publicAPI: { protocolOverview: io.read } }));

const START = Date.parse("2026-11-22T12:00:00Z");
const tip = (slot: number, extra: Partial<ProtocolTip> = {}): ProtocolTip => ({
  status: "ok",
  observedSlot: String(slot),
  observedAt: new Date(Date.now() - 5000).toISOString(),
  stableTargetSlot: String(slot - 2160),
  coveredSlot: String(slot - 3000),
  distanceSlots: "840",
  stabilitySlots: 2160,
  history: [],
  ...extra,
});
const reply = (next: ProtocolTip, chain = "cardano", network = "mainnet") => ({ generatedAt: "", chains: [{ chain, network, tip: next, venues: [] }] });
const wait = (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms); });
let hidden = false;
const setHidden = (value: boolean) => act(async () => {
  hidden = value;
  document.dispatchEvent(new Event("visibilitychange"));
});
const view = (initial = tip(10_000), loadedAt = START) => render(<ChainTip initial={initial} chain="cardano" network="mainnet" loadedAt={loadedAt} />);
const observed = () => screen.getByTestId("tip-observed");

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date", "setTimeout", "clearTimeout"] });
  vi.setSystemTime(START);
  hidden = false;
  vi.spyOn(document, "hidden", "get").mockImplementation(() => hidden);
  io.read.mockReset().mockImplementation(async () => reply(tip(20_000)));
});
afterEach(() => { cleanup(); vi.useRealTimers(); vi.restoreAllMocks(); });

it("polls once a minute, not before, and shows the new tip", async () => {
  view();
  await wait(59_999);
  expect(io.read).not.toHaveBeenCalled();
  expect(observed()).toHaveTextContent("10,000");
  await wait(1);
  expect(io.read).toHaveBeenCalledTimes(1);
  expect(observed()).toHaveTextContent("20,000");
  expect(screen.getByTestId("tip-covered")).toHaveTextContent("17,000");
  expect(screen.getByTestId("tip-age")).toHaveTextContent("Observed 5 s ago");
  await wait(120_000);
  expect(io.read).toHaveBeenCalledTimes(3);
});

it("replaces the status, distance and both trends along with the slot", async () => {
  const history = [1, 2].map(n => ({ at: new Date(START - (3 - n) * 300_000).toISOString(), observedSlot: String(n * 1000), coveredSlot: String(n * 100), distanceSlots: String(n * 10), stableTargetSlot: String(n * 900) }));
  io.read.mockImplementation(async () => reply(tip(20_000, { status: "stale", distanceSlots: null, history })));
  view();
  expect(screen.getAllByTestId("spark-empty")).toHaveLength(2);
  await wait(60_000);
  expect(screen.getByTestId("tip-status")).toHaveTextContent("Stale");
  expect(observed()).toHaveTextContent("Last observed slot");
  expect(screen.getByTestId("tip-distance").querySelector("dd")).toHaveTextContent(/^—$/);
  expect(screen.getAllByTestId("spark")).toHaveLength(2);
});

it("keeps the last values through a failure and recovers on the next poll", async () => {
  view();
  await wait(60_000);
  io.read.mockRejectedValueOnce(new Error("down"));
  await wait(60_000);
  expect(observed()).toHaveTextContent("20,000");
  expect(screen.getByRole("status")).toHaveTextContent("Update failed, retrying");
  io.read.mockImplementation(async () => reply(tip(30_000)));
  await wait(60_000);
  expect(observed()).toHaveTextContent("30,000");
  expect(screen.queryByRole("status")).toBeNull();
});

it.each([["midnight", "mainnet"], ["cardano", "preprod"]])("never shows a tip from %s %s", async (chain, network) => {
  io.read.mockImplementation(async () => reply(tip(99_000), chain, network));
  view();
  await wait(60_000);
  expect(observed()).toHaveTextContent("10,000");
  expect(screen.getByRole("status")).toBeInTheDocument();
});

it("pauses while hidden and catches up on return", async () => {
  view();
  await setHidden(true);
  await wait(300_000);
  expect(io.read).not.toHaveBeenCalled();
  await setHidden(false);
  await wait(0);
  expect(io.read).toHaveBeenCalledTimes(1);
});

it("does not add requests when tabs are switched inside a minute", async () => {
  view();
  for (let i = 0; i < 5; i++) {
    await setHidden(true);
    await wait(1000);
    await setHidden(false);
    await wait(1000);
  }
  expect(io.read).not.toHaveBeenCalled();
  await wait(50_000);
  expect(io.read).toHaveBeenCalledTimes(1);
});

it("refreshes a page restored with data older than a minute at once", async () => {
  view(tip(10_000), START - 90_000);
  await wait(0);
  expect(io.read).toHaveBeenCalledTimes(1);
});

it("still polls within a minute when the browser clock trails the server", async () => {
  view(tip(10_000), START + 600_000);
  await wait(60_000);
  expect(io.read).toHaveBeenCalledTimes(1);
});

it("prefers a newer server render to an older poll", async () => {
  const { rerender } = view();
  await wait(60_000);
  expect(observed()).toHaveTextContent("20,000");
  rerender(<ChainTip initial={tip(25_000)} chain="cardano" network="mainnet" loadedAt={Date.now()} />);
  expect(observed()).toHaveTextContent("25,000");
});

it("cancels the request and the timer on unmount", async () => {
  io.read.mockImplementation(() => new Promise(() => {}));
  const { unmount } = view();
  await wait(60_000);
  const { signal } = io.read.mock.calls[0][0] as { signal: AbortSignal };
  unmount();
  expect(signal.aborted).toBe(true);
  await wait(180_000);
  expect(io.read).toHaveBeenCalledTimes(1);
});
