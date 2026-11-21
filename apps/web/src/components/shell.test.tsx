import { afterEach, expect, it, vi } from "vitest";
import { cleanup, render, screen, within } from "@testing-library/react";
import { Shell } from "./shell";

vi.mock("./site-header", () => ({ SiteHeader: () => <header /> }));
vi.mock("./trading-status", () => ({ TradingStatus: () => null }));
afterEach(cleanup);

it("restores footer branding and useful destinations with canonical navigation icons", () => {
  render(<Shell><h1>Market</h1></Shell>);
  const footer = within(screen.getByRole("contentinfo"));
  expect(footer.getByRole("link", { name: "Aggro PRO home" })).toHaveAttribute("href", "/");
  expect(footer.getByTestId("aggro-mark")).toBeInTheDocument();
  const social = footer.getByRole("link", { name: "Aggro on X (@aggro_pro)" });
  expect(social).toHaveAttribute("href", "https://x.com/aggro_pro");
  expect(social).toHaveAttribute("target", "_blank");
  expect(social).toHaveAttribute("rel", "noopener noreferrer");
  expect(social.querySelector("svg")).toHaveAttribute("aria-hidden", "true");
  const navigation = within(footer.getByRole("navigation", { name: "Footer" }));
  expect(navigation.getAllByRole("link")).toHaveLength(5);
  expect(navigation.getByRole("link", { name: "Protocol" })).toHaveAttribute("href", "/protocol");
  const order = (name: string) => navigation.getByRole("link", { name }).className.match(/lg:order-\d/)?.[0];
  expect(["Market", "Collections", "Favorites", "Protocol", "Fee benefits"].map(order)).toEqual(["lg:order-1", "lg:order-2", "lg:order-3", "lg:order-4", "lg:order-5"]);
  expect(footer.getByRole("navigation", { name: "Footer" })).toHaveClass("lg:grid-cols-3");
  expect(navigation.queryByRole("link", { name: "Redemptions" })).not.toBeInTheDocument();
  const market = navigation.getByRole("link", { name: "Market" });
  const collections = navigation.getByRole("link", { name: "Collections" });
  expect(market).toHaveAttribute("href", "/");
  expect(collections).toHaveAttribute("href", "/collections");
  expect(market.querySelector("svg")).toHaveClass("lucide-compass");
  expect(collections.querySelector("svg")).toHaveClass("lucide-grid-2x2");
  for (const link of [market, collections]) {
    expect(link).toHaveClass("items-center", "gap-2", "min-h-11", "rounded-[var(--radius-control)]");
    expect(link.querySelectorAll("svg")).toHaveLength(1);
  }
  expect(footer.getByText(/One feed/)).toBeInTheDocument();
  expect(footer.getByText(/only on Aggro/)).toBeInTheDocument();
  expect(footer.getByText(/From every venue on Cardano/)).toBeInTheDocument();
  expect(navigation.getByRole("link", { name: "Favorites" })).toHaveAttribute("href", "/favorites");
  expect(navigation.getByRole("link", { name: "Fee benefits" })).toHaveAttribute("href", "/discounts");
  expect(footer.getByText("Coming soon")).toBeInTheDocument();
  expect(screen.getByRole("link", { name: "Skip to content" })).toHaveAttribute("href", "#main-content");
});
