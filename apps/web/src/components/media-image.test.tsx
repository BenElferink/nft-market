import { afterEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { renderToStaticMarkup } from "react-dom/server";
import { imageLoadState, MediaImage } from "./media-image";
import { MediaDeliveryProvider } from "./media-context";
import { mediaRequestScheduler } from "@/lib/media-gateways";

afterEach(() => { cleanup(); vi.useRealTimers(); vi.unstubAllGlobals(); vi.restoreAllMocks(); });

const cid = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ";
const source = `ipfs://${cid}/art.png`;
const gateways = ["https://image-a.example/ipfs/", "https://image-b.example/ipfs/"];
const delivery = { small: "https://images.example/thumb?token=signed", large: "https://images.example/large?token=signed" };

function mockViewport() {
  const observers: { callback: IntersectionObserverCallback; target?: Element; disconnected?: boolean }[] = [];
  vi.stubGlobal("IntersectionObserver", class {
    entry: (typeof observers)[number];
    constructor(callback: IntersectionObserverCallback) { this.entry = { callback }; observers.push(this.entry); }
    observe(target: Element) { this.entry.target = target; }
    disconnect() { this.entry.disconnected = true; }
  });
  return (visible: boolean, target?: Element) => act(() => {
    for (const observer of observers) if (!observer.disconnected && (!target || observer.target === target)) observer.callback([{ isIntersecting: visible, target: observer.target } as IntersectionObserverEntry], {} as IntersectionObserver);
  });
}

describe("imageLoadState", () => {
  it("detects cached and failed images", () => {
    const pending = document.createElement("img");
    Object.defineProperty(pending, "complete", { value: false });
    expect(imageLoadState(pending)).toBe("pending");

    const cached = document.createElement("img");
    Object.defineProperty(cached, "complete", { value: true });
    Object.defineProperty(cached, "naturalWidth", { value: 120 });
    expect(imageLoadState(cached)).toBe("ready");

    const broken = document.createElement("img");
    Object.defineProperty(broken, "complete", { value: true });
    Object.defineProperty(broken, "naturalWidth", { value: 0 });
    expect(imageLoadState(broken)).toBe("failed");
  });
});

describe("MediaImage", () => {
  it("replaces a failed compact logo with stock artwork without overflowing status text", () => {
    render(<MediaImage src="/logo.png" alt="Collection logo" fallbackSrc="/art/logo.svg" compact />);
    fireEvent.error(screen.getByRole("img"));
    expect(screen.getByRole("status", { name: "Collection logo unavailable" }).querySelector("img")).toHaveAttribute("src", "/art/logo.svg");
    expect(screen.queryByText("◇")).toBeNull();
    expect(screen.queryByText("Media unavailable")).toBeNull();
  });
  it("keeps an offscreen custom-gateway image queued when its original provider is removed", () => {
    const intersect = mockViewport();
    const custom = "https://offscreen-media-old.example/ipfs/";
    const replacement = "https://offscreen-media-new.example/ipfs/";
    const raw = `${custom}${cid}/Folder/art%20work.png`;
    const { rerender } = render(<MediaDeliveryProvider gateways={[custom, replacement]}><div><MediaImage src={raw} alt="Offscreen custom" /></div></MediaDeliveryProvider>);
    expect(screen.getByRole("img")).not.toHaveAttribute("src");
    expect(screen.getByRole("img")).toHaveStyle({ opacity: "0" });
    rerender(<MediaDeliveryProvider gateways={[replacement]}><div><MediaImage src={raw} alt="Offscreen custom" /></div></MediaDeliveryProvider>);
    expect(screen.getByRole("img")).not.toHaveAttribute("src");
    intersect(true);
    expect(screen.getByRole("img")).toHaveAttribute("src", `${replacement}${cid}/Folder/art%20work.png`);
    expect(screen.getByRole("img").style.opacity).toBe("");
  });

  it("retains a custom gateway's CID and encoded path after that gateway is removed", () => {
    const intersect = mockViewport();
    const custom = "https://retired-media.example/ipfs/";
    const replacement = "https://replacement-media.example/ipfs/";
    const raw = `${custom}${cid}/Folder/art%20work.png`;
    const { rerender } = render(<MediaDeliveryProvider gateways={[custom, replacement]}><div><MediaImage src={raw} delivery={delivery} alt="Custom source" priority detail /></div></MediaDeliveryProvider>);
    const hero = screen.getByRole("img");
    expect(hero).toHaveAttribute("src", delivery.large);
    rerender(<MediaDeliveryProvider gateways={[replacement]}><div><MediaImage src={raw} delivery={delivery} alt="Custom source" priority detail /></div></MediaDeliveryProvider>);
    expect(screen.getByRole("img")).toBe(hero);
    fireEvent.error(hero);
    intersect(true);
    expect(screen.getByRole("img")).toHaveAttribute("src", `${replacement}${cid}/Folder/art%20work.png`);
  });

  it("keeps the original deadline through config updates and selects the latest fallback on timeout", () => {
    vi.useFakeTimers();
    const intersect = mockViewport();
    const replacement = "https://timeout-media.example/ipfs/";
    const { rerender } = render(<MediaDeliveryProvider><div><MediaImage src={source} delivery={delivery} alt="Timed hero" priority detail /></div></MediaDeliveryProvider>);
    const hero = screen.getByRole("img");
    act(() => vi.advanceTimersByTime(10_000));
    rerender(<MediaDeliveryProvider gateways={[replacement]}><div><MediaImage src={source} delivery={delivery} alt="Timed hero" priority detail /></div></MediaDeliveryProvider>);
    act(() => vi.advanceTimersByTime(9_999));
    expect(screen.getByRole("img")).toBe(hero);
    expect(hero).toHaveAttribute("src", delivery.large);
    act(() => vi.advanceTimersByTime(1));
    intersect(true);
    expect(screen.getByRole("img")).toHaveAttribute("src", `${replacement}${cid}/art.png`);
  });

  it("settles a queued fallback when config removes every untried provider", () => {
    const intersect = mockViewport();
    const pool = ["https://queue-media-a.example/ipfs/", "https://queue-media-b.example/ipfs/"];
    const blockers = Array.from({ length: 6 }, () => mediaRequestScheduler.observe("https://busy-media.example/image.png"));
    try {
      const { container, rerender } = render(<MediaDeliveryProvider gateways={pool}><div><MediaImage src={source} alt="Removed fallback" priority detail interactive /></div></MediaDeliveryProvider>);
      const first = screen.getByRole("img");
      const failedGateway = `${new URL(first.getAttribute("src")!).origin}/ipfs/`;
      fireEvent.error(first);
      intersect(true);
      expect(screen.getByRole("img")).not.toHaveAttribute("src");
      rerender(<MediaDeliveryProvider gateways={[failedGateway]}><div><MediaImage src={source} alt="Removed fallback" priority detail interactive /></div></MediaDeliveryProvider>);
      act(() => blockers[0]());
      expect(screen.getByRole("status")).toHaveAccessibleName("Removed fallback unavailable");
      expect(container.querySelector('img[src=""]')).toBeNull();
      expect(screen.getByRole("button", { name: "Retry media" })).toBeVisible();
    } finally {
      act(() => blockers.forEach(release => release()));
    }
  });

  it("preserves an optimized hero through gateway configuration updates and uses the new pool on failure", () => {
    const intersect = mockViewport();
    const { rerender } = render(<MediaDeliveryProvider><div><MediaImage src={source} delivery={delivery} alt="Stable hero" priority detail /></div></MediaDeliveryProvider>);
    const hero = screen.getByRole("img");
    rerender(<MediaDeliveryProvider gateways={[gateways[1]]}><div><MediaImage src={source} delivery={delivery} alt="Stable hero" priority detail /></div></MediaDeliveryProvider>);
    expect(screen.getByRole("img")).toBe(hero);
    expect(hero).toHaveAttribute("src", delivery.large);
    fireEvent.error(hero);
    intersect(true);
    expect(screen.getByRole("img").getAttribute("src")).toBe(`${gateways[1]}${cid}/art.png`);
  });

  it("adopts config before a queued request but never restarts a loaded direct image", () => {
    const intersect = mockViewport();
    const { rerender } = render(<MediaDeliveryProvider><div><MediaImage src={source} alt="Stable direct" /></div></MediaDeliveryProvider>);
    rerender(<MediaDeliveryProvider gateways={[gateways[0]]}><div><MediaImage src={source} alt="Stable direct" /></div></MediaDeliveryProvider>);
    intersect(true);
    const image = screen.getByRole("img");
    expect(image).toHaveAttribute("src", `${gateways[0]}${cid}/art.png`);
    fireEvent.load(image);
    rerender(<MediaDeliveryProvider gateways={[gateways[1]]}><div><MediaImage src={source} alt="Stable direct" /></div></MediaDeliveryProvider>);
    expect(screen.getByRole("img")).toBe(image);
    expect(image).toHaveAttribute("src", `${gateways[0]}${cid}/art.png`);
    expect(screen.queryByTestId("media-skeleton")).toBeNull();
  });
  it("loads ordinary media directly, exposes failures, and resets for a new source", () => {
    const error = vi.fn();
    const one = "https://gateway.pinata.cloud/ipfs/one";
    const two = "https://gateway.pinata.cloud/ipfs/two";
    const { rerender } = render(<MediaImage src={one} alt="NFT" onError={error} />);
    expect(screen.getByRole("img")).toHaveAttribute("src", one);
    fireEvent.error(screen.getByRole("img"));
    expect(screen.queryByRole("img")).toBeNull();
    expect(error).toHaveBeenCalledOnce();
    expect(screen.getByRole("status")).toHaveAccessibleName("NFT unavailable");
    rerender(<MediaImage src={two} alt="NFT" onError={error} />);
    expect(screen.getByRole("img")).toHaveAttribute("src", two);
    fireEvent.load(screen.getByRole("img"));
    expect(screen.queryByTestId("media-skeleton")).toBeNull();
  });
  it("skips the skeleton when the image is already cached on mount", () => {
    const origCreateElement = document.createElement.bind(document);
    vi.spyOn(document, "createElement").mockImplementation((tag, options) => {
      const el = origCreateElement(tag, options);
      if (tag === "img") {
        Object.defineProperty(el, "complete", { value: true, configurable: true });
        Object.defineProperty(el, "naturalWidth", { value: 120, configurable: true });
      }
      return el;
    });

    render(
      <div className="relative h-10 w-10">
        <MediaImage src="/cached.png" alt="Cached" className="h-full w-full" />
      </div>,
    );

    expect(screen.queryByTestId("media-skeleton")).not.toBeInTheDocument();
    vi.restoreAllMocks();
  });

  it("covers the image with a skeleton until load, then removes it", () => {
    const { container } = render(
      <div className="relative h-10 w-10">
        <MediaImage src="/art.svg" alt="Alpha" className="h-full w-full" />
      </div>,
    );
    const img = screen.getByRole("img", { name: "Alpha" });
    expect(screen.getByTestId("media-skeleton")).toBeInTheDocument();
    fireEvent.load(img);
    expect(screen.queryByTestId("media-skeleton")).not.toBeInTheDocument();
    expect(container.querySelector("img")).toBe(img);
  });

  it("folds generated art onto the locked stock url", () => {
    render(
      <div className="relative h-10 w-10">
        <MediaImage src="/api/art/unique-unit?kind=token" alt="Stock" />
      </div>,
    );
    expect(screen.getByRole("img", { name: "Stock" })).toHaveAttribute(
      "src",
      "/art/token.svg",
    );
  });

  it("replaces failed images with local artwork and removes the skeleton", () => {
    const { container } = render(
      <div className="relative h-10 w-10">
        <MediaImage src="/missing.png" alt="Gone" />
      </div>,
    );
    fireEvent.error(screen.getByRole("img", { name: "Gone" }));
    expect(container.querySelector("img")).toHaveAttribute("src", "/art/token.svg");
    expect(screen.queryByTestId("media-skeleton")).not.toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveAccessibleName("Gone unavailable");
    expect(screen.queryByText("Media unavailable")).toBeNull();
  });

  it("settles both managed deadlines on stock artwork without another remote request", () => {
    vi.useFakeTimers();
    const intersect = mockViewport();
    const { container } = render(<MediaDeliveryProvider gateways={gateways}><div><MediaImage src={source} delivery={delivery} alt="Timed out" detail priority /></div></MediaDeliveryProvider>);
    act(() => vi.advanceTimersByTime(20_000));
    intersect(true);
    expect(screen.getByRole("img")).not.toHaveAttribute("src", delivery.large);
    act(() => vi.advanceTimersByTime(20_000));
    const placeholder = container.querySelector("img");
    expect(placeholder).toHaveAttribute("src", "/art/token.svg");
    expect(screen.getByRole("status")).toHaveAccessibleName("Timed out unavailable");
    expect(screen.queryByTestId("media-skeleton")).toBeNull();
    act(() => vi.advanceTimersByTime(120_000));
    expect(container.querySelector("img")).toBe(placeholder);
    expect(vi.getTimerCount()).toBe(0);
  });

  it("never retries failed stock artwork or accepts late events after a source change", () => {
    vi.useFakeTimers();
    const error = vi.fn();
    const loaded = vi.fn();
    const { container, rerender } = render(<MediaImage src="/missing.png" alt="Old" onError={error} onLoad={loaded} interactive />);
    const original = screen.getByRole("img");
    fireEvent.error(original);
    const placeholder = container.querySelector("img")!;
    expect(placeholder).toHaveAttribute("src", "/art/token.svg");
    expect(placeholder).not.toHaveAttribute("srcset");
    fireEvent.error(placeholder);
    fireEvent.load(placeholder);
    act(() => vi.advanceTimersByTime(60_000));
    expect(container.querySelector("img")).toBe(placeholder);
    expect(placeholder).toHaveStyle({ visibility: "hidden" });
    expect(error).toHaveBeenCalledOnce();
    expect(loaded).not.toHaveBeenCalled();
    expect(screen.getByRole("button", { name: "Retry media" })).toBeVisible();
    rerender(<MediaImage src="/new.png" alt="New" onError={error} onLoad={loaded} interactive />);
    fireEvent.error(placeholder);
    fireEvent.error(original);
    fireEvent.load(original);
    act(() => vi.advanceTimersByTime(60_000));
    expect(screen.getByRole("img", { name: "New" })).toHaveAttribute("src", "/new.png");
    expect(screen.queryByRole("status")).toBeNull();
    expect(error).toHaveBeenCalledOnce();
    expect(loaded).not.toHaveBeenCalled();
  });

  it.each(["link", "button"])("keeps exhausted thumbnail artwork free of actions inside a %s", (parent) => {
    const image = <MediaImage src="/missing.png" alt="Linked artwork" />;
    const { container } = render(parent === "link" ? <a href="https://example.com/asset">{image}</a> : <button type="button">{image}</button>);
    fireEvent.error(screen.getByRole("img"));
    expect(screen.getByRole("status").querySelector("img")).toHaveAttribute("src", "/art/token.svg");
    expect(container.querySelector("a a, a button, button a, button button")).toBeNull();
    expect(screen.getByRole("status")).toHaveTextContent("");
  });

  it("renders a high-priority optimized hero in SSR while managed thumbnails wait for the viewport", () => {
    const hero = renderToStaticMarkup(<MediaImage src={source} alt="Hero" delivery={delivery} priority detail />);
    expect(hero).toContain(`src="${delivery.large.replaceAll("&", "&amp;")}"`);
    expect(hero).toContain("fetchPriority=\"high\"");
    expect(hero).toContain("loading=\"eager\"");
    expect(hero).toContain("384w");
    const thumb = renderToStaticMarkup(<MediaImage src={source} alt="Card" delivery={delivery} />);
    expect(thumb).not.toContain("src=");
    expect(thumb).not.toContain("srcSet=");
  });

  it("uses the optimized descriptor without rewriting and falls back directly once", async () => {
    render(<MediaDeliveryProvider gateways={gateways}><MediaImage src={source} alt="NFT" delivery={delivery} priority /></MediaDeliveryProvider>);
    expect(screen.getByRole("img")).toHaveAttribute("src", delivery.small);
    expect(screen.getByRole("img")).toHaveAttribute("srcset", `${delivery.small} 384w, ${delivery.large} 1024w`);
    fireEvent.error(screen.getByRole("img"));
    await waitFor(() => expect(screen.getByRole("img").getAttribute("src")).toContain(`/ipfs/${cid}/art.png`));
    expect(screen.getByRole("img")).not.toHaveAttribute("srcset");
    fireEvent.error(screen.getByRole("img"));
    expect(screen.getByRole("status")).toBeVisible();
    expect(screen.getByRole("status").querySelector("img")).toHaveAttribute("src", "/art/token.svg");
    expect(screen.queryByRole("button")).toBeNull();
    expect(screen.queryByRole("link")).toBeNull();
  });

  it("tries two distinct direct origins and then offers detail-only recovery controls", async () => {
    render(<MediaDeliveryProvider gateways={gateways}><MediaImage src={source} alt="NFT" detail interactive priority /></MediaDeliveryProvider>);
    const first = screen.getByRole("img").getAttribute("src")!;
    fireEvent.error(screen.getByRole("img"));
    await waitFor(() => expect(screen.getByRole("img")).toHaveAttribute("src"));
    const second = screen.getByRole("img").getAttribute("src")!;
    expect(new URL(first).origin).not.toBe(new URL(second).origin);
    fireEvent.error(screen.getByRole("img"));
    expect(screen.getByRole("status").querySelector("img")).toHaveAttribute("src", "/art/token.svg");
    expect(screen.getByRole("link", { name: "Open original" })).toHaveAttribute("href", `https://gateway.pinata.cloud/ipfs/${cid}/art.png`);
    fireEvent.click(screen.getByRole("button", { name: "Retry media" }));
    expect(screen.getByRole("img")).toHaveAttribute("src", first);
  });

  it("starts deadlines only in the viewport, cancels hidden pending work and retries after twelve seconds", () => {
    vi.useFakeTimers();
    const intersect = mockViewport();
    render(<MediaDeliveryProvider gateways={gateways}><div><MediaImage src={source} alt="NFT" /></div></MediaDeliveryProvider>);
    expect(screen.getByRole("img")).not.toHaveAttribute("src");
    act(() => vi.advanceTimersByTime(60_000));
    expect(screen.queryByRole("status")).toBeNull();
    intersect(true);
    const first = screen.getByRole("img").getAttribute("src");
    expect(first).toBeTruthy();
    intersect(false);
    expect(screen.getByRole("img")).not.toHaveAttribute("src");
    act(() => vi.advanceTimersByTime(60_000));
    expect(screen.queryByRole("status")).toBeNull();
    intersect(true);
    act(() => vi.advanceTimersByTime(11_999));
    expect(screen.getByRole("img")).toHaveAttribute("src", first);
    act(() => vi.advanceTimersByTime(1));
    intersect(true);
    expect(screen.getByRole("img").getAttribute("src")).not.toBe(first);
    fireEvent.load(screen.getByRole("img"));
    act(() => vi.advanceTimersByTime(60_000));
    expect(screen.queryByRole("status")).toBeNull();
    expect(screen.queryByTestId("media-skeleton")).toBeNull();
  });

  it("uses a twenty-second detail deadline and ignores events from replaced sources", () => {
    vi.useFakeTimers();
    const intersect = mockViewport();
    const { rerender, unmount } = render(<MediaImage src={source} alt="Old" delivery={delivery} detail priority />);
    const old = screen.getByRole("img");
    act(() => vi.advanceTimersByTime(12_000));
    expect(screen.getByRole("img")).toHaveAttribute("src", delivery.large);
    rerender(<MediaImage src={`ipfs://${cid}/other.png`} alt="New" delivery={delivery} detail priority />);
    fireEvent.error(old);
    fireEvent.load(old);
    expect(screen.getByRole("img", { name: "New" })).toHaveAttribute("src", delivery.large);
    act(() => vi.advanceTimersByTime(19_999));
    expect(screen.getByRole("img")).toHaveAttribute("src", delivery.large);
    act(() => vi.advanceTimersByTime(1));
    intersect(true);
    expect(screen.getByRole("img").getAttribute("src")).toContain("/other.png");
    unmount();
    act(() => vi.advanceTimersByTime(60_000));
  });

  it("queues visible requests, removes hidden queued work and frees leases on unmount", () => {
    const intersect = mockViewport();
    const { container, unmount } = render(<MediaDeliveryProvider gateways={[gateways[0]]}>{Array.from({ length: 8 }, (_, index) => <div key={index} data-media={index}><MediaImage src={`ipfs://${cid}/${index}.png`} alt={`NFT ${index}`} /></div>)}</MediaDeliveryProvider>);
    intersect(true);
    expect(container.querySelectorAll("img[src]")).toHaveLength(6);
    intersect(false, container.querySelector('[data-media="7"]')!);
    fireEvent.load(screen.getByRole("img", { name: "NFT 0" }));
    expect(screen.getByRole("img", { name: "NFT 6" })).toHaveAttribute("src");
    expect(screen.getByRole("img", { name: "NFT 7" })).not.toHaveAttribute("src");
    unmount();
    render(<div><MediaImage src={source} alt="After unmount" /></div>);
    intersect(true);
    expect(screen.getByRole("img", { name: "After unmount" })).toHaveAttribute("src");
  });

  it("settles a cached managed image after its viewport grant without retaining a deadline", () => {
    vi.useFakeTimers();
    const intersect = mockViewport();
    const create = document.createElement.bind(document);
    vi.spyOn(document, "createElement").mockImplementation((tag, options) => {
      const element = create(tag, options);
      if (tag === "img") {
        Object.defineProperty(element, "complete", { value: true, configurable: true });
        Object.defineProperty(element, "naturalWidth", { value: 256, configurable: true });
      }
      return element;
    });
    render(<div><MediaImage src={source} alt="Cached IPFS" /></div>);
    expect(screen.getByTestId("media-skeleton")).toBeVisible();
    intersect(true);
    expect(screen.queryByTestId("media-skeleton")).toBeNull();
    act(() => vi.advanceTimersByTime(60_000));
    expect(screen.queryByRole("status")).toBeNull();
  });
});
