import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { createRef } from "react";
import { ActivityFeed, ActivityRow } from "./activity-feed";
import type { ActivityEvent } from "@/lib/catalog-types";

afterEach(() => {
  cleanup();
});

beforeEach(() => {
  class ImmediateResizeObserver {
    callback: ResizeObserverCallback;
    constructor(callback: ResizeObserverCallback) {
      this.callback = callback;
    }
    observe(target: Element) {
      this.callback(
        [{ target, contentRect: target.getBoundingClientRect() } as ResizeObserverEntry],
        this as unknown as ResizeObserver,
      );
    }
    unobserve() {}
    disconnect() {}
  }
  globalThis.ResizeObserver = ImmediateResizeObserver as unknown as typeof ResizeObserver;
  Object.defineProperty(HTMLElement.prototype, "clientHeight", {
    configurable: true,
    get() {
      return 400;
    },
  });
  Object.defineProperty(HTMLElement.prototype, "clientWidth", {
    configurable: true,
    get() {
      return 400;
    },
  });
  HTMLElement.prototype.getBoundingClientRect = function getBoundingClientRect() {
    return {
      x: 0,
      y: 0,
      top: 0,
      left: 0,
      right: 400,
      bottom: 400,
      width: 400,
      height: 400,
      toJSON: () => {},
    };
  };
});

function event(n: number): ActivityEvent {
  return {
    id: `e${n}`,
    label: `Listed Alpha ${n} at 10 ADA`,
    venue: "aggro",
    chain: "cardano",
    href: "/asset/a",
    ago: `${n}h ago`,
    at: Date.now() - n * 3_600_000,
    kind: "list",
  };
}

const events = Array.from({ length: 80 }, (_, i) => event(i + 1));

describe("ActivityFeed", () => {
  it.each([
    ["list", "Listed"], ["sale", "Sold"], ["update-price", "Price updated"], ["unlist", "Unlisted"],
    ["bid", "Offer placed"], ["accept", "Offer accepted"], ["reject", "Offer rejected"], ["cancel", "Offer cancelled"],
  ] as const)("uses the shared full %s label without replacing the native row content", (kind, label) => {
    render(<ActivityRow event={{ ...event(1), kind }} />);
    const badge = screen.getByTestId("activity-kind");
    expect(badge).toHaveTextContent(label);
    const icon = badge.querySelector("svg");
    expect(icon).not.toBeNull();
    expect(icon?.closest("[aria-hidden='true']")).not.toBeNull();
    const link = screen.getByTestId("activity-row");
    expect(link).toHaveAttribute("href", "/asset/a");
    expect(link).toHaveAccessibleName(new RegExp(label));
    expect(link).toHaveAccessibleName(/Listed Alpha 1 at 10 ADA/);
    expect(link).not.toHaveAttribute("aria-label");
    expect(screen.getByTestId("event-ago")).toHaveTextContent("1h ago");
  });

  it("virtualizes a long tape and sizes to a matched column plus inset", () => {
    const matchRef = createRef<HTMLDivElement>();
    const host = document.createElement("div");
    Object.defineProperty(host, "offsetHeight", { configurable: true, value: 200 });
    (matchRef as { current: HTMLDivElement | null }).current = host;

    render(<ActivityFeed events={events} matchRef={matchRef} inset={24} toolbar={<p>Tape</p>} />);
    const feed = screen.getByTestId("activity-feed");
    expect(feed).toHaveStyle({ height: "248px" });
    expect(screen.getByTestId("activity-feed-scroller")).toBeInTheDocument();
    expect(screen.getByText("Tape")).toBeInTheDocument();
    expect(screen.getByTestId("chain-filter-all")).toHaveAttribute("aria-checked", "true");
    expect(screen.getByTestId("chain-filter-midnight")).toBeDisabled();
    expect(screen.getAllByTestId("activity-row").length).toBeGreaterThan(0);
    expect(screen.getAllByTestId("activity-row").length).toBeLessThan(events.length);
  });

  it("shows a quiet thumb by default and can hide media", () => {
    const { rerender } = render(<ActivityFeed events={[event(1)]} heightPx={300} />);
    expect(screen.getByTestId("activity-thumb")).toBeInTheDocument();
    expect(screen.getByTestId("activity-thumb").querySelector("img")).toBeNull();
    rerender(<ActivityFeed events={[event(1)]} heightPx={300} showMedia={false} />);
    expect(screen.queryByTestId("activity-thumb")).not.toBeInTheDocument();
  });

  it("shows a skeleton while the browser loads activity images", () => {
    render(<ActivityFeed events={[{ ...event(1), image: "/hero.svg" }]} heightPx={300} />);
    const thumb = screen.getByTestId("activity-thumb");
    const img = thumb.querySelector("img");
    expect(img).toHaveAttribute("src", "/hero.svg");
    expect(thumb.querySelector("[data-testid=media-skeleton]")).toBeInTheDocument();
    fireEvent.load(img!);
    expect(thumb.querySelector("[data-testid=media-skeleton]")).toBeNull();
  });

  it("uses token artwork when a compact activity image fails", () => {
    render(<ActivityFeed events={[{ ...event(1), image: "/missing.png" }]} heightPx={300} />);
    const thumb = screen.getByTestId("activity-thumb");
    fireEvent.error(thumb.querySelector("img")!);
    expect(thumb.querySelector("img")).toHaveAttribute("src", "/art/token.svg");
    expect(thumb.querySelector("[data-testid=media-skeleton]")).toBeNull();
    expect(thumb).toHaveTextContent("");
    expect(thumb.querySelector("button, a")).toBeNull();
  });

  it("fills a parent instead of using a measured pixel height", () => {
    render(<ActivityFeed events={[event(1)]} fillParent />);
    const feed = screen.getByTestId("activity-feed");
    expect(feed).not.toHaveStyle({ height: "240px" });
    expect(feed.className).toMatch(/flex-1/);
  });

  it("tints list/bid/sale chips and shows relative time", () => {
    render(
      <ActivityFeed
        heightPx={300}
        events={[
          { ...event(1), kind: "list", at: Date.now() - 3 * 60_000, ago: "stale" },
          { ...event(2), kind: "bid", label: "Bid ₳12", at: Date.now() - 3_600_000, ago: "stale" },
          { ...event(3), kind: "sale", label: "Sold Alpha", at: Date.now() - 2 * 86_400_000, ago: "stale" },
        ]}
      />,
    );
    const rows = screen.getAllByTestId("activity-row");
    expect(rows[0]!.querySelector('[data-testid="activity-kind"]')).toHaveClass("chip-cardano");
    expect(rows[0]!.querySelector(".kind-dot")).toHaveClass("kind-list");
    expect(rows[1]!.querySelector('[data-testid="activity-kind"]')).toHaveClass("chip-accent");
    expect(rows[2]!.querySelector('[data-testid="activity-kind"]')).toHaveClass("chip-up");
    expect(screen.getAllByTestId("event-ago").map((node) => node.textContent)).toEqual([
      "3m ago",
      "1h ago",
      "2d ago",
    ]);
    const venueBadge = screen.getAllByTestId("venue-badge")[0];
    expect(venueBadge).toHaveAttribute("data-venue", "aggro");
    expect(venueBadge).toHaveAttribute("data-chain", "cardano");
    expect(venueBadge.querySelector(".chain-currency-symbol")).toHaveAttribute("data-chain", "cardano");
    expect(screen.queryByTestId("chain-badge")).not.toBeInTheDocument();
  });

  it("can omit chain filter and badges", () => {
    render(<ActivityFeed events={[event(1)]} heightPx={300} showChain={false} />);
    expect(screen.queryByTestId("chain-filter")).not.toBeInTheDocument();
    expect(screen.queryByTestId("chain-badge")).not.toBeInTheDocument();
    expect(screen.getByTestId("activity-kind")).toBeInTheDocument();
    expect(screen.getByTestId("venue-badge")).toHaveAttribute("data-venue", "aggro");
    expect(screen.getByTestId("venue-badge")).toHaveAttribute("data-chain", "cardano");
  });

  it("truncates a long label and keeps a 40px thumb", () => {
    render(
      <ActivityFeed
        heightPx={300}
        events={[{ ...event(1), label: "超長活動列".repeat(20) }]}
      />,
    );
    const row = screen.getByTestId("activity-row");
    expect(row.querySelector("p")).toHaveClass("truncate");
    expect(screen.getByTestId("activity-thumb")).toHaveClass("h-10", "w-10", "rounded-xl", "shrink-0");
  });

  it("renders a row without a link when href is missing", () => {
    render(
      <ActivityFeed
        heightPx={300}
        events={[{ ...event(1), href: undefined }]}
      />,
    );
    expect(screen.getByTestId("activity-row").tagName).toBe("DIV");
  });

  it("filters events by venue", () => {
    render(
      <ActivityFeed
        heightPx={300}
        events={[
          event(1),
          { ...event(2), id: "jpg", label: "Listed on JPG", venue: "jpg-v3" },
        ]}
      />,
    );
    expect(screen.getByText("Listed Alpha 1 at 10 ADA")).toBeInTheDocument();
    expect(screen.getByText("Listed on JPG")).toBeInTheDocument();
    fireEvent.click(screen.getByTestId("venue-filter"));
    fireEvent.click(screen.getByRole("option", { name: "Aggro" }));
    expect(screen.getByText("Listed Alpha 1 at 10 ADA")).toBeInTheDocument();
    expect(screen.queryByText("Listed on JPG")).not.toBeInTheDocument();
  });

  it("hides reserved-chain events when Cardano is selected", () => {
    render(
      <ActivityFeed
        heightPx={300}
        events={[
          event(1),
          { ...event(2), id: "btc", label: "Listed ordinal", chain: "midnight" },
        ]}
      />,
    );
    expect(screen.getByText("Listed Alpha 1 at 10 ADA")).toBeInTheDocument();
    expect(screen.getByText("Listed ordinal")).toBeInTheDocument();
    fireEvent.click(screen.getByTestId("chain-filter-cardano"));
    expect(screen.getByText("Listed Alpha 1 at 10 ADA")).toBeInTheDocument();
    expect(screen.queryByText("Listed ordinal")).not.toBeInTheDocument();
    expect(screen.getByTestId("venue-badge")).toHaveAttribute("data-chain", "cardano");
    expect(screen.queryByTestId("chain-badge")).not.toBeInTheDocument();
    fireEvent.click(screen.getByTestId("chain-filter-all"));
    expect(screen.getAllByTestId("venue-badge")).toHaveLength(2);
  });
});

describe("activity thumbnails", () => {
  const unit = "c".repeat(56) + "01";
  it("uses the API thumb256 route when the row has a unit and image", () => {
    const { container } = render(<ActivityRow event={{ ...event(1), unit, image: "ipfs://QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ/a.png" }} />);
    const img = container.querySelector('[data-testid="activity-thumb"] img')!;
    expect(img.getAttribute("src")).toMatch(new RegExp(`/ipfs/asset/${unit}/thumb256$`));
    expect(img).not.toHaveAttribute("srcset");
  });
  it("keeps the legacy source without a unit", () => {
    const { container } = render(<ActivityRow event={{ ...event(1), unit: "", image: "https://files.example/a.png" }} />);
    expect(container.querySelector('[data-testid="activity-thumb"] img')).toHaveAttribute("src", "https://files.example/a.png");
  });
});
