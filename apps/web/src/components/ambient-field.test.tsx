import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
} from "@testing-library/react";
import { AmbientField } from "./ambient-field";
import { AppearanceSwitch } from "./appearance";
import { FRAGMENT_TRANSITION_LIFETIME, REEL_CHARACTERS, TOKEN_COUNT } from "./ambient-glyphs";

let reduced = false;
let motionChanged: (() => void) | undefined;
let frames: Map<number, FrameRequestCallback>;
const fillText = vi.fn();
const clearRect = vi.fn();
const drawImage = vi.fn();

beforeEach(() => {
  vi.useFakeTimers();
  reduced = false;
  frames = new Map();
  let frameID = 0;
  vi.spyOn(window, "matchMedia").mockImplementation(
    (query) =>
      ({
        get matches() { return reduced; },
        media: query,
        addEventListener: vi.fn((_event, callback) => { motionChanged = callback as () => void; }),
        removeEventListener: vi.fn(),
      }) as unknown as MediaQueryList,
  );
  vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockReturnValue({
    clearRect,
    fillText,
    setTransform: vi.fn(),
    beginPath: vi.fn(),
    moveTo: vi.fn(),
    lineTo: vi.fn(),
    drawImage,
    measureText: vi.fn(() => ({ width: 13.2 })),
    save: vi.fn(),
    restore: vi.fn(),
    rect: vi.fn(),
    clip: vi.fn(),
  } as unknown as CanvasRenderingContext2D);
  vi.spyOn(window, "requestAnimationFrame").mockImplementation((callback) => {
    frames.set(++frameID, callback);
    return frameID;
  });
  vi.spyOn(window, "cancelAnimationFrame").mockImplementation((id) => {
    frames.delete(id);
  });
});

afterEach(() => {
  localStorage.clear();
  act(() => window.dispatchEvent(new StorageEvent("storage")));
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
  vi.clearAllMocks();
});

function paint(time: number) {
  const pending = [...frames.values()];
  frames.clear();
  act(() => pending.forEach((callback) => callback(time)));
}

describe("ambient rendering lifecycle", () => {
  it("has no idle frame loop and stops when a ripple finishes", () => {
    render(<AmbientField />);
    expect(frames.size).toBe(0);
    expect(drawImage).toHaveBeenCalled();
    fireEvent(window, new MouseEvent("pointerdown", { clientX: 40, clientY: 60 }));
    expect(frames.size).toBe(1);
    paint(performance.now() + 100);
    expect(fillText).toHaveBeenCalled();
    expect(screen.getByTestId("ambient-canvas")).toHaveAttribute(
      "data-active",
      "true",
    );
    for (let elapsed = 100; elapsed <= 3500; elapsed += 50) paint(performance.now() + elapsed);
    expect(frames.size).toBe(0);
    expect(screen.getByTestId("ambient-canvas")).toHaveAttribute(
      "data-active",
      "false",
    );
  });
  it("draws the static field without animation for reduced motion", () => {
    reduced = true;
    render(<AmbientField />);
    fireEvent(window, new MouseEvent("pointerdown", { clientX: 40, clientY: 60 }));
    expect(frames.size).toBe(0);
    expect(drawImage).toHaveBeenCalled();
    expect(vi.getTimerCount()).toBe(0);
    expect(screen.getByTestId("ambient-canvas")).toHaveAttribute(
      "data-motion",
      "static",
    );
  });
  it("pauses mutations and interaction immediately when reduced motion changes", () => {
    render(<AmbientField />);
    fireEvent(window, new MouseEvent("pointermove", { clientX: 40, clientY: 60 }));
    expect(frames.size).toBe(1);
    reduced = true;
    act(() => motionChanged?.());
    expect(frames.size).toBe(0);
    expect(vi.getTimerCount()).toBe(0);
    drawImage.mockClear();
    act(() => vi.advanceTimersByTime(5000));
    expect(drawImage).not.toHaveBeenCalled();
    reduced = false;
    act(() => motionChanged?.());
    expect(vi.getTimerCount()).toBe(1);
    expect(frames.size).toBe(0);
  });
  it("cancels its pending work when unmounted", () => {
    const { unmount } = render(<AmbientField />);
    act(() => vi.advanceTimersByTime(1800));
    expect(frames.size).toBe(1);
    unmount();
    expect(frames.size).toBe(0);
    expect(vi.getTimerCount()).toBe(0);
  });
  it("rolls sparse hashes using cached characters then stops until the next mutation", () => {
    render(<AmbientField />);
    expect(vi.getTimerCount()).toBe(1);
    drawImage.mockClear();
    act(() => vi.advanceTimersByTime(1800));
    expect(screen.getByTestId("ambient-canvas")).toHaveAttribute("data-revision", "1");
    expect(frames.size).toBe(1);
    const textDraws = fillText.mock.calls.length;
    paint(performance.now());
    expect(screen.getByTestId("ambient-canvas")).toHaveAttribute("data-active", "true");
    expect(Number(screen.getByTestId("ambient-canvas").dataset.reels)).toBeGreaterThan(0);
    expect(drawImage).toHaveBeenCalled();
    // Reel frames blit individual cached characters rather than rasterizing text.
    expect(drawImage.mock.calls.some(call => call[3] === 20)).toBe(true);
    paint(performance.now() + FRAGMENT_TRANSITION_LIFETIME);
    expect(fillText.mock.calls.length).toBe(textDraws);
    expect(frames.size).toBe(0);
    expect(screen.getByTestId("ambient-canvas")).toHaveAttribute("data-active", "false");
    expect(screen.getByTestId("ambient-canvas")).toHaveAttribute("data-reels", "0");
    expect(vi.getTimerCount()).toBe(1);
  });
  it("coalesces reels and ripples, and drops reels when geometry is rebuilt", () => {
    render(<AmbientField />);
    fireEvent(window, new MouseEvent("pointerdown", { clientX: 40, clientY: 60 }));
    act(() => vi.advanceTimersByTime(1800));
    expect(frames.size).toBe(1);
    paint(performance.now());
    expect(screen.getByTestId("ambient-canvas")).toHaveAttribute("data-waves", "1");
    expect(Number(screen.getByTestId("ambient-canvas").dataset.reels)).toBeGreaterThan(0);
    fireEvent(window, new Event("resize"));
    expect(screen.getByTestId("ambient-canvas")).toHaveAttribute("data-reels", "0");
    for (let elapsed = 50; elapsed <= 3500; elapsed += 50) paint(performance.now() + elapsed);
    expect(frames.size).toBe(0);
  });
  it("cancels active text reels on reduced motion and resumes from a still field", () => {
    render(<AmbientField />);
    act(() => vi.advanceTimersByTime(1800));
    paint(performance.now());
    reduced = true;
    act(() => motionChanged?.());
    expect(frames.size).toBe(0);
    expect(vi.getTimerCount()).toBe(0);
    expect(screen.getByTestId("ambient-canvas")).toHaveAttribute("data-reels", "0");
    reduced = false;
    act(() => motionChanged?.());
    expect(frames.size).toBe(0);
    expect(vi.getTimerCount()).toBe(1);
  });
  it("redraws on resize without restarting animation", () => {
    render(<AmbientField />);
    drawImage.mockClear();
    fireEvent(window, new Event("resize"));
    expect(drawImage).toHaveBeenCalled();
    expect(frames.size).toBe(0);
  });
  it("coalesces rapid input into one frame and caps simultaneous waves", () => {
    render(<AmbientField />);
    for (let i = 0; i < 20; i++) {
      fireEvent(window, new MouseEvent("pointerdown", { clientX: 40, clientY: 60 }));
    }
    expect(frames.size).toBe(1);
    paint(performance.now() + 100);
    expect(screen.getByTestId("ambient-canvas")).toHaveAttribute("data-waves", "4");
  });
  it("settles a hover back to a still field", () => {
    render(<AmbientField />);
    fireEvent(window, new MouseEvent("pointermove", { clientX: 40, clientY: 60 }));
    expect(frames.size).toBe(1);
    for (let elapsed = 0; elapsed <= 2000; elapsed += 50) paint(performance.now() + elapsed);
    expect(frames.size).toBe(0);
    expect(screen.getByTestId("ambient-canvas")).toHaveAttribute("data-active", "false");
  });
  it("rebuilds the cached ink on theme changes without an idle loop", async () => {
    render(<AmbientField />);
    const calls = fillText.mock.calls.length;
    await act(async () => document.documentElement.style.setProperty("--ambient-ink", "#bbaaff"));
    expect(fillText.mock.calls.length).toBe(calls + TOKEN_COUNT + REEL_CHARACTERS.length);
    expect(frames.size).toBe(0);
    document.documentElement.style.removeProperty("--ambient-ink");
  });
  it("cancels pending rendering on disable and hidden documents", () => {
    render(
      <>
        <AmbientField />
        <AppearanceSwitch />
      </>,
    );
    act(() => vi.advanceTimersByTime(1800));
    paint(performance.now());
    expect(frames.size).toBe(1);
    drawImage.mockClear();
    fireEvent.click(screen.getByRole("button"));
    expect(frames.size).toBe(0);
    expect(vi.getTimerCount()).toBe(0);
    expect(screen.getByTestId("ambient-canvas")).toHaveAttribute("data-reels", "0");
    expect(drawImage).toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button"));
    act(() => vi.advanceTimersByTime(1800));
    paint(performance.now());
    expect(frames.size).toBe(1);
    vi.spyOn(document, "visibilityState", "get").mockReturnValue("hidden");
    fireEvent(document, new Event("visibilitychange"));
    expect(frames.size).toBe(0);
    expect(vi.getTimerCount()).toBe(0);
    expect(screen.getByTestId("ambient-canvas")).toHaveAttribute("data-reels", "0");
    fireEvent(window, new MouseEvent("pointerdown", { clientX: 40, clientY: 60 }));
    expect(frames.size).toBe(0);
  });
});
