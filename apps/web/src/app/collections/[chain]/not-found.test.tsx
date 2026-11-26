import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import CollectionNotFound, { generateMetadata } from "./not-found";

const io = vi.hoisted(() => ({ coverage: vi.fn() }));
vi.mock("@/lib/protocol-loader", () => ({ loadCatalogueCoverage: io.coverage }));

beforeEach(() => vi.clearAllMocks());
afterEach(cleanup);

it("says how far mainnet indexing has reached", async () => {
  io.coverage.mockResolvedValue({ coveredSlot: "51707081", network: "mainnet" });
  render(await CollectionNotFound());
  expect(screen.getByText("Collection not in the catalog yet")).toBeInTheDocument();
  expect(screen.getByText(/has reached mints through 27 Jan 2022\. Collections first minted later appear/)).toBeInTheDocument();
  expect(screen.getByRole("link", { name: "Explore collections" })).toHaveAttribute("href", "/collections");
});
it("shows the slot, not a mainnet date, on a test network", async () => {
  io.coverage.mockResolvedValue({ coveredSlot: "1234567", network: "preprod" });
  render(await CollectionNotFound());
  expect(screen.getByText(/has reached slot 1,234,567\./)).toBeInTheDocument();
});
it("falls back to the plain copy when coverage is unavailable", async () => {
  io.coverage.mockResolvedValue(null);
  render(await CollectionNotFound());
  expect(screen.getByText(/That collection is not in the catalog yet/)).toBeInTheDocument();
});
it("titles the page Not found", async () => {
  const metadata = await generateMetadata();
  expect(metadata.title).toBe("Not found");
});
