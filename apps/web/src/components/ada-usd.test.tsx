import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import { AdaUsdProvider, useAdaUsdRate } from "./ada-usd";

function CurrentRate() {
  const rate = useAdaUsdRate();
  return <output aria-label="ADA USD rate">{rate ?? "Unavailable"}</output>;
}
afterEach(() => { cleanup(); vi.unstubAllGlobals(); });

describe("public API exchange-rate reads", () => {
  it("fetches the rate through the public API and displays a valid quote", async () => {
    const fetcher = vi.fn(async () => new Response('{"usdPerAda":0.42}', { headers: { "content-type": "application/json" } }));
    vi.stubGlobal("fetch", fetcher);
    render(<AdaUsdProvider><CurrentRate /></AdaUsdProvider>);
    expect(await screen.findByText("0.42")).toBeInTheDocument();
    expect(new URL(String(fetcher.mock.calls[0][0])).pathname).toBe("/rates/ada-usd");
  });

  it.each([null, 0, -1, "invalid"])("keeps the last valid quote for an unusable rate %s", async (value) => {
    const fetcher = vi.fn(async () => new Response(JSON.stringify({ usdPerAda: value }), { headers: { "content-type": "application/json" } }));
    vi.stubGlobal("fetch", fetcher);
    render(<AdaUsdProvider initialUsdPerAda={0.5}><CurrentRate /></AdaUsdProvider>);
    await waitFor(() => expect(fetcher).toHaveBeenCalledOnce());
    expect(screen.getByLabelText("ADA USD rate")).toHaveTextContent("0.5");
  });

  it("keeps an unavailable quote when the API is offline", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => { throw new Error("API offline"); }));
    render(<AdaUsdProvider><CurrentRate /></AdaUsdProvider>);
    expect(screen.getByLabelText("ADA USD rate")).toHaveTextContent("Unavailable");
  });
});
