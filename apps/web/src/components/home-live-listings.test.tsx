import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import type { Listing } from "@aggro/types";
import { HomeLiveListings } from "./home-live-listings";

vi.mock("@/components/catalog-desks", () => ({
  ListingExplorer: ({ listings }: { listings: Listing[] }) => <section aria-label="Live listings">{listings.length ? listings.map(row => <p key={row.id}>{row.name}</p>) : "No listed assets."}</section>,
}));
afterEach(() => { cleanup(); vi.unstubAllGlobals(); });

describe("public API live listing reads", () => {
  it("shows a loading state until the remote response is received", async () => {
    let finish!: (response: Response) => void;
    vi.stubGlobal("fetch", vi.fn(() => new Promise<Response>(resolve => { finish = resolve; })));
    render(<HomeLiveListings />);
    expect(screen.getByRole("region", { name: "Loading live listings" })).toHaveAttribute("aria-busy", "true");
    finish(new Response("[]", { headers: { "content-type": "application/json" } }));
    expect(await screen.findByText("No listed assets.")).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Loading live listings" })).not.toBeInTheDocument();
  });

  it("loads live asks from the configured public API", async () => {
    const fetcher = vi.fn(async () => new Response('[{"id":"ask","name":"Current asset"}]', { headers: { "content-type": "application/json" } }));
    vi.stubGlobal("fetch", fetcher);
    render(<HomeLiveListings />);
    expect(await screen.findByText("Current asset")).toBeInTheDocument();
    await waitFor(() => expect(fetcher).toHaveBeenCalledOnce());
    expect(new URL(String(fetcher.mock.calls[0][0])).pathname).toBe("/listings");
  });

  it("shows an unavailable state instead of an empty market when the API rejects the read", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => new Response('{"error":"Market unavailable."}', { status: 503, headers: { "content-type": "application/json" } })));
    render(<HomeLiveListings />);
    expect(await screen.findByText("Live listings are temporarily unavailable.")).toBeInTheDocument();
    expect(screen.queryByText("No listed assets.")).not.toBeInTheDocument();
  });
});
