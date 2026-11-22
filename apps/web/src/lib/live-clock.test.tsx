import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { act, cleanup, render, screen } from "@testing-library/react";
import { renderToString } from "react-dom/server";
import { hydrateRoot } from "react-dom/client";
import { TimeAgo } from "@/components/time-ago";
import { LiveClockProvider, useLiveText } from "./live-clock";

const START = Date.parse("2026-11-22T12:00:00.250Z");
const wait = (ms: number) => act(() => { vi.advanceTimersByTime(ms); });

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date", "setTimeout", "clearTimeout"] });
  vi.setSystemTime(START);
});
afterEach(() => { cleanup(); vi.useRealTimers(); });

it("advances every second on the wall-clock boundary, then rolls into minutes and hours", () => {
  render(<p data-testid="age"><TimeAgo at={Math.floor(START / 1000) * 1000} /></p>);
  const age = screen.getByTestId("age");
  expect(age).toHaveTextContent("0s ago");
  wait(749);
  expect(age).toHaveTextContent("0s ago");
  wait(1);
  for (let second = 1; second < 60; second++) {
    expect(age).toHaveTextContent(`${second}s ago`);
    wait(1000);
  }
  expect(age).toHaveTextContent("1m ago");
  wait(59 * 60_000);
  expect(age).toHaveTextContent("1h ago");
});

it("shares one timer between every label and stops it after the last unmount", () => {
  const before = vi.getTimerCount();
  const view = render(<>{Array.from({ length: 200 }, (_, i) => <p key={i}><TimeAgo at={START - i * 1000} /></p>)}</>);
  expect(vi.getTimerCount()).toBe(before + 1);
  wait(3000);
  expect(vi.getTimerCount()).toBe(before + 1);
  view.unmount();
  expect(vi.getTimerCount()).toBe(before);
});

it("renders a label only when its text changes", () => {
  let renders = 0;
  function Minute() {
    const text = useLiveText(now => String(Math.floor(now / 60_000)));
    renders++;
    return text;
  }
  render(<Minute />);
  const first = renders;
  wait(50_000);
  expect(renders).toBe(first);
  wait(10_000);
  expect(renders).toBeGreaterThan(first);
});

it("hydrates from the server's time without a mismatch, then follows the browser's", async () => {
  const tree = <LiveClockProvider renderedAt={START}><p><TimeAgo at={START - 10_000} /></p></LiveClockProvider>;
  const host = document.createElement("div");
  host.innerHTML = renderToString(tree);
  expect(host).toHaveTextContent("10s ago");
  vi.setSystemTime(START + 7000);
  const onRecoverableError = vi.fn();
  const error = vi.spyOn(console, "error");
  let root: ReturnType<typeof hydrateRoot>;
  await act(async () => { root = hydrateRoot(host, tree, { onRecoverableError }); });
  expect(host).toHaveTextContent("17s ago");
  expect(onRecoverableError).not.toHaveBeenCalled();
  expect(error).not.toHaveBeenCalled();
  act(() => root.unmount());
  error.mockRestore();
});
