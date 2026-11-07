import { SERVICE_ADDRESS } from "@aggro/types";
import { afterEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { AssetOwner } from "./asset-owner";
import { stakeAddressFrom } from "@/lib/cardano-address";

const owner = SERVICE_ADDRESS;
const live =
  "addr1qxfrw3lmvlpsvemjpgmkqkwtkzv8wueggf9aavvzyt2akpw7nsavexls6g59x007aucn2etqp2q4rd0929z2ukcn78fsy4cypg";
const unit = `${"a".repeat(56)}01`;

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

describe("AssetOwner", () => {
  it("shows the indexed seller stake, then replaces it with the live holder stake", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation(async () => new Response(JSON.stringify({ address: live, stakeAddress: "stake1u9liveholder000000000000000000000000000000000000000000" }), { headers: { "content-type": "application/json" } })),
    );
    render(<AssetOwner chain="cardano" unit={unit} fallback={owner} />);
    expect(screen.getByTestId("asset-owner")).toHaveAttribute("title", stakeAddressFrom(owner));
    await waitFor(() =>
      expect(screen.getByTestId("asset-owner")).toHaveAttribute(
        "title",
        "stake1u9liveholder000000000000000000000000000000000000000000",
      ),
    );
  });

  it("renders a verified payment-only owner without inventing a stake address or showing a lookup failure", async () => {
    const paymentOnly = "Ae2tdPwUPEYwFx4dmJheyNPPYXtvHbJLeCaA96o6Y2iiUL18cAt7AizN2zG";
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response(JSON.stringify({ address: paymentOnly, stakeAddress: null }), { headers: { "content-type": "application/json" } })));
    render(<AssetOwner chain="cardano" unit={unit} fallback={owner} />);
    await waitFor(() => expect(screen.getByTestId("asset-owner")).toHaveAttribute("title", paymentOnly));
    expect(screen.getByText("Owner", { exact: true })).toBeInTheDocument();
    expect(screen.queryByText("Indexed seller")).not.toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Retry owner lookup" })).not.toBeInTheDocument();
  });

  it("does not promote an indexed seller when the live holder cannot be identified", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response(JSON.stringify({ address: null, stakeAddress: null }), { headers: { "content-type": "application/json" } })));
    render(<AssetOwner chain="cardano" unit={unit} fallback={owner} />);
    expect(await screen.findByText("Live owner not identified.")).toBeInTheDocument();
    expect(screen.getByText("Indexed seller")).toBeInTheDocument();
    expect(screen.queryByText("Owner", { exact: true })).not.toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Retry owner lookup" })).not.toBeInTheDocument();
  });

  it("uses the new indexed fallback when switching assets and the new live lookup fails", async () => {
    const fetcher = vi.fn()
      .mockImplementationOnce(async () => new Response(JSON.stringify({ address: live, stakeAddress: "stake1previous-holder" }), { headers: { "content-type": "application/json" } }))
      .mockImplementationOnce(async () => new Response('{"error":"Holder lookup unavailable."}', { status: 503, headers: { "content-type": "application/json" } }));
    vi.stubGlobal("fetch", fetcher);
    const { rerender } = render(<AssetOwner chain="cardano" unit={unit} fallback={owner} />);
    await waitFor(() => expect(screen.getByTestId("asset-owner")).toHaveAttribute("title", "stake1previous-holder"));
    rerender(<AssetOwner chain="cardano" unit={`${"b".repeat(56)}02`} fallback={owner} />);
    await waitFor(() => expect(fetcher).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(screen.getByTestId("asset-owner")).toHaveAttribute("title", stakeAddressFrom(owner)));
    expect(await screen.findByText("Live owner unavailable.")).toBeInTheDocument();
    expect(screen.getByText("Indexed seller")).toBeInTheDocument();
  });

  it("reports a deadline and recovers only on an explicit retry", async () => {
    vi.useFakeTimers();
    let firstSignal: AbortSignal | undefined;
    const fetcher = vi.fn()
      .mockImplementationOnce((_url: URL, options: RequestInit) => new Promise((_resolve, reject) => {
        firstSignal = options.signal ?? undefined;
        firstSignal?.addEventListener("abort", () => reject(firstSignal?.reason), { once: true });
      }))
      .mockImplementationOnce(async () => new Response(JSON.stringify({ address: live, stakeAddress: null }), { headers: { "content-type": "application/json" } }));
    vi.stubGlobal("fetch", fetcher);
    render(<AssetOwner chain="cardano" unit={unit} fallback={owner} />);
    expect(screen.getByRole("status")).toHaveTextContent("Checking live owner");
    await act(async () => { await vi.advanceTimersByTimeAsync(10_000); });
    expect(firstSignal?.aborted).toBe(true);
    expect(screen.getByRole("alert")).toHaveTextContent("Live owner unavailable.");
    expect(fetcher).toHaveBeenCalledTimes(1);
    vi.useRealTimers();
    fireEvent.click(screen.getByRole("button", { name: "Retry owner lookup" }));
    await waitFor(() => expect(screen.getByTestId("asset-owner")).toHaveAttribute("title", live));
    expect(screen.queryByRole("status")).not.toBeInTheDocument();
    expect(fetcher).toHaveBeenCalledTimes(2);
  });

  it("aborts obsolete lookups and ignores a late result after changing assets", async () => {
    let finishFirst: ((response: Response) => void) | undefined;
    let firstSignal: AbortSignal | undefined;
    const fetcher = vi.fn()
      .mockImplementationOnce((_url: URL, options: RequestInit) => {
        firstSignal = options.signal ?? undefined;
        return new Promise<Response>((resolve) => { finishFirst = resolve; });
      })
      .mockImplementationOnce(async () => new Response(JSON.stringify({ address: null, stakeAddress: null }), { headers: { "content-type": "application/json" } }));
    vi.stubGlobal("fetch", fetcher);
    const { rerender, unmount } = render(<AssetOwner chain="cardano" unit={unit} />);
    rerender(<AssetOwner chain="cardano" unit={`${"b".repeat(56)}02`} fallback={owner} />);
    expect(firstSignal?.aborted).toBe(true);
    await screen.findByText("Live owner not identified.");
    finishFirst?.(new Response(JSON.stringify({ address: live, stakeAddress: "stake1obsolete" }), { headers: { "content-type": "application/json" } }));
    await waitFor(() => expect(screen.getByTestId("asset-owner")).toHaveAttribute("title", stakeAddressFrom(owner)));
    expect(screen.getByText("Indexed seller")).toBeInTheDocument();
    unmount();
  });
});
