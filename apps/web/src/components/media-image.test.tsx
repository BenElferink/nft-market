import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { renderToStaticMarkup } from "react-dom/server";
import { hydrateRoot } from "react-dom/client";
import { StrictMode } from "react";
import { imageLoadState, MediaImage } from "./media-image";

beforeEach(() => vi.stubEnv("NEXT_PUBLIC_API_URL", "https://api.qa.example"));
afterEach(() => { cleanup(); vi.useRealTimers(); vi.restoreAllMocks(); vi.unstubAllEnvs(); });
const cid = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ";
const source = `ipfs://${cid}/art.png`;
const direct = `https://api.qa.example/ipfs/${cid}/art.png`;

it("distinguishes pending, cached and broken native images", () => {
  expect(imageLoadState(null)).toBe("pending");
  const img = document.createElement("img");
  Object.defineProperty(img, "complete", { value: false, configurable: true });
  expect(imageLoadState(img)).toBe("pending");
  Object.defineProperty(img, "complete", { value: true });
  Object.defineProperty(img, "naturalWidth", { value: 100, configurable: true });
  expect(imageLoadState(img)).toBe("ready");
  Object.defineProperty(img, "naturalWidth", { value: 0 });
  expect(imageLoadState(img)).toBe("failed");
});

describe("native media loading", () => {
  it("includes lazy thumbnail and eager hero sources in the initial server HTML", () => {
    const thumb = renderToStaticMarkup(<MediaImage src={source} alt="Card" />);
    expect(thumb).toContain(`src="${direct}"`);
    expect(thumb).toContain('loading="lazy"');
    expect(thumb).not.toContain("opacity");
    expect(thumb).not.toContain("media-skeleton");
    const hero = renderToStaticMarkup(<MediaImage src={source} alt="Hero" priority decoding="auto" />);
    expect(hero).toContain(`src="${direct}"`);
    expect(hero).toContain('loading="eager"');
    expect(hero).toContain('fetchPriority="high"');
    expect(hero).toContain('decoding="auto"');
  });

  it("gives every image its source immediately without a six-request queue", () => {
    const { container } = render(<>{Array.from({ length: 12 }, (_, i) => <MediaImage key={i} src={`ipfs://${cid}/${i}.png`} alt={`Item ${i}`} />)}</>);
    expect(container.querySelectorAll("img[src]")).toHaveLength(12);
    expect(screen.getAllByTestId("media-skeleton")).toHaveLength(12);
    expect(container.querySelector('[style*="opacity"]')).toBeNull();
  });

  it("allows slow requests to finish without a deadline or source restart", () => {
    vi.useFakeTimers();
    render(<MediaImage src={source} alt="Slow" />);
    const img = screen.getByRole("img");
    act(() => vi.advanceTimersByTime(120_000));
    expect(screen.getByRole("img")).toBe(img);
    expect(img).toHaveAttribute("src", direct);
    expect(screen.queryByRole("status")).toBeNull();
    expect(screen.getByTestId("media-skeleton")).toHaveAttribute("aria-hidden", "true");
    fireEvent.load(img);
    expect(screen.getByRole("img")).toBe(img);
    expect(screen.queryByTestId("media-skeleton")).toBeNull();
  });

  it("keeps ordinary and private upload URLs intact", () => {
    const raw = "https://api.aggro.pro/media/owner?signature=original";
    render(<MediaImage src={raw} alt="Owner" />);
    expect(screen.getByRole("img")).toHaveAttribute("src", raw);
  });

  it.each(["token", "logo", "banner"])("uses local %s art after a real error without retrying automatically", kind => {
    const error = vi.fn();
    render(<MediaImage src={source} alt="Missing" fallbackSrc={`/art/${kind}.svg`} onError={error} />);
    const img = screen.getByRole("img");
    fireEvent.error(img);
    const status = screen.getByRole("status", { name: "Missing unavailable" });
    const stock = status.querySelector("img")!;
    expect(stock).toHaveAttribute("src", `/art/${kind}.svg`);
    expect(screen.queryByTestId("media-skeleton")).toBeNull();
    expect(status).toHaveTextContent("");
    expect(screen.queryByText("Media unavailable")).toBeNull();
    fireEvent.error(stock);
    expect(stock).toHaveStyle({ visibility: "hidden" });
    fireEvent.error(img);
    expect(error).toHaveBeenCalledOnce();
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("keeps card and thumbnail failure states free of nested controls", () => {
    const { container } = render(<a href="https://example.com/asset"><MediaImage src={source} alt="Card" /></a>);
    fireEvent.error(screen.getByRole("img"));
    expect(container.querySelector("a a, a button")).toBeNull();
    expect(screen.getByRole("status").querySelector("img")).toHaveAttribute("src", "/art/token.svg");
  });

  it("allows an explicit detail retry and ignores events from the old attempt", () => {
    const error = vi.fn(), loaded = vi.fn();
    render(<MediaImage src={source} alt="Detail" interactive onError={error} onLoad={loaded} />);
    const old = screen.getByRole("img");
    fireEvent.error(old);
    expect(screen.getByRole("link", { name: "Open original" })).toHaveAttribute("href", direct);
    fireEvent.click(screen.getByRole("button", { name: "Retry media" }));
    const retry = screen.getByRole("img");
    expect(retry).not.toBe(old);
    expect(retry).toHaveAttribute("src", direct);
    expect(screen.getByTestId("media-skeleton")).toBeInTheDocument();
    fireEvent.error(old); fireEvent.load(old);
    expect(screen.queryByRole("status")).toBeNull();
    expect(loaded).not.toHaveBeenCalled();
    fireEvent.load(retry);
    expect(screen.queryByTestId("media-skeleton")).toBeNull();
    expect(loaded).toHaveBeenCalledOnce();
    expect(error).toHaveBeenCalledOnce();
  });

  it("resets failure on source changes and ignores unmounted source events", () => {
    const { rerender } = render(<MediaImage src={source} alt="Old" />);
    const old = screen.getByRole("img");
    fireEvent.error(old);
    rerender(<MediaImage src="/new.png" alt="New" />);
    fireEvent.error(old); fireEvent.load(old);
    expect(screen.getByRole("img", { name: "New" })).toHaveAttribute("src", "/new.png");
    expect(screen.queryByRole("status")).toBeNull();
    expect(screen.getByTestId("media-skeleton")).toBeInTheDocument();
    fireEvent.load(screen.getByRole("img", { name: "New" }));
    expect(screen.queryByTestId("media-skeleton")).toBeNull();
  });

  it("recovers a broken image whose error happened before hydration", () => {
    const create = document.createElement.bind(document);
    vi.spyOn(document, "createElement").mockImplementation((tag, options) => {
      const element = create(tag, options);
      if (tag === "img") {
        Object.defineProperty(element, "complete", { value: true });
        Object.defineProperty(element, "naturalWidth", { value: 0 });
      }
      return element;
    });
    render(<MediaImage src={source} alt="Already failed" />);
    expect(screen.getByRole("status").querySelector("img")).toHaveAttribute("src", "/art/token.svg");
  });
});


it("keeps explicit error recovery working under StrictMode", () => {
  render(<StrictMode><MediaImage src={source} alt="Strict" interactive /></StrictMode>);
  expect(screen.getByTestId("media-skeleton")).toBeInTheDocument();
  fireEvent.error(screen.getByRole("img"));
  expect(screen.getByRole("status")).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "Retry media" }));
  fireEvent.load(screen.getByRole("img"));
  expect(screen.queryByRole("status")).toBeNull();
  expect(screen.queryByTestId("media-skeleton")).toBeNull();
  expect(screen.getByRole("img")).toHaveAttribute("src", direct);
});

it.each(["ready", "failed"])("hydrates server HTML after an image is %s before handlers attached", async state => {
  const container = document.createElement("div");
  let root: ReturnType<typeof hydrateRoot> | undefined;
  try {
    document.body.append(container);
    container.innerHTML = renderToStaticMarkup(<MediaImage src={source} alt="Hydrated" />);
    const img = container.querySelector("img")!;
    expect(img).toHaveAttribute("src", direct);
    Object.defineProperty(img, "complete", { value: true });
    Object.defineProperty(img, "naturalWidth", { value: state === "ready" ? 100 : 0 });
    await act(async () => { root = hydrateRoot(container, <MediaImage src={source} alt="Hydrated" />); });
    if (state === "failed") expect(container.querySelector('[role="status"] img')).toHaveAttribute("src", "/art/token.svg");
    else expect(container.querySelector("img")).toBe(img);
    expect(container.querySelector('[data-testid="media-skeleton"]')).toBeNull();
  } finally {
    try {
      await act(async () => root?.unmount());
    } finally {
      container.remove();
    }
  }
});


it("makes one API media request and shows stock on failure without client gateway attempts", () => {
  const error = vi.fn();
  render(<MediaImage src={source} alt="API artwork" onError={error} />);
  const img = screen.getByRole("img");
  expect(img).toHaveAttribute("src", direct);
  expect(img).not.toHaveAttribute("crossorigin");
  expect(img.getAttribute("src")).not.toMatch(/pinata|token|key/i);
  fireEvent.error(img);
  expect(screen.getByRole("status").querySelector("img")).toHaveAttribute("src", "/art/token.svg");
  fireEvent.load(img); fireEvent.error(img);
  expect(error).toHaveBeenCalledOnce();
});

it("uses the configured API origin for IPFS loading and explicit recovery", () => {
  vi.stubEnv("NEXT_PUBLIC_API_URL", "http://127.0.0.1:43110/backend/");
  const configured = `http://127.0.0.1:43110/ipfs/${cid}/art.png`;
  expect(renderToStaticMarkup(<MediaImage src={source} alt="Configured artwork" />)).toContain(`src="${configured}"`);
  render(<MediaImage src={source} alt="Configured artwork" interactive />);
  expect(screen.getByRole("img")).toHaveAttribute("src", configured);
  fireEvent.error(screen.getByRole("img"));
  expect(screen.getByRole("link", { name: "Open original" })).toHaveAttribute("href", configured);
  fireEvent.click(screen.getByRole("button", { name: "Retry media" }));
  expect(screen.getByRole("img")).toHaveAttribute("src", configured);
});
