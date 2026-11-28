import { SERVICE_ADDRESS } from "@aggro/types";
import { afterEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { AssetOwner, QUIET_OWNER_RETRY_MS } from "./asset-owner";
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
    expect(screen.getByTestId("asset-owner")).toHaveAttribute("data-value", stakeAddressFrom(owner));
    await waitFor(() =>
      expect(screen.getByTestId("asset-owner")).toHaveAttribute(
        "data-value",
        "stake1u9liveholder000000000000000000000000000000000000000000",
      ),
    );
  });

  it("renders a verified payment-only owner without inventing a stake address or showing a lookup failure", async () => {
    const paymentOnly = "Ae2tdPwUPEYwFx4dmJheyNPPYXtvHbJLeCaA96o6Y2iiUL18cAt7AizN2zG";
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response(JSON.stringify({ address: paymentOnly, stakeAddress: null }), { headers: { "content-type": "application/json" } })));
    render(<AssetOwner chain="cardano" unit={unit} fallback={owner} />);
    await waitFor(() => expect(screen.getByTestId("asset-owner")).toHaveAttribute("data-value", paymentOnly));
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

  it("keeps the new indexed fallback and a quiet checking state when switching assets and the new live lookup fails", async () => {
    const fetcher = vi.fn()
      .mockImplementationOnce(async () => new Response(JSON.stringify({ address: live, stakeAddress: "stake1previous-holder" }), { headers: { "content-type": "application/json" } }))
      .mockImplementation(async () => new Response('{"error":"Holder lookup unavailable."}', { status: 503, headers: { "content-type": "application/json" } }));
    vi.stubGlobal("fetch", fetcher);
    const { rerender } = render(<AssetOwner chain="cardano" unit={unit} fallback={owner} />);
    await waitFor(() => expect(screen.getByTestId("asset-owner")).toHaveAttribute("data-value", "stake1previous-holder"));
    rerender(<AssetOwner chain="cardano" unit={`${"b".repeat(56)}02`} fallback={owner} />);
    await waitFor(() => expect(fetcher).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(screen.getByTestId("asset-owner")).toHaveAttribute("data-value", stakeAddressFrom(owner)));
    expect(screen.getByText("Indexed seller")).toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveTextContent("Checking live owner");
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("retries a typed unavailable owner quietly and shows the owner once it resolves", async () => {
    vi.useFakeTimers();
    const fetcher = vi.fn()
      .mockImplementationOnce(async () => new Response(JSON.stringify({ address: null, stakeAddress: null, reason: "unavailable" }), { headers: { "content-type": "application/json" } }))
      .mockImplementationOnce(async () => new Response(JSON.stringify({ address: live, stakeAddress: null }), { headers: { "content-type": "application/json" } }));
    vi.stubGlobal("fetch", fetcher);
    render(<AssetOwner chain="cardano" unit={unit} fallback={owner} />);
    await act(async () => { await vi.advanceTimersByTimeAsync(0); });
    expect(screen.getByRole("status")).toHaveTextContent("Checking live owner");
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    await act(async () => { await vi.advanceTimersByTimeAsync(QUIET_OWNER_RETRY_MS[0]); });
    expect(fetcher).toHaveBeenCalledTimes(2);
    expect(screen.getByTestId("asset-owner")).toHaveAttribute("data-value", live);
    expect(screen.queryByRole("status")).not.toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("retries a deadline quietly, then reports it and recovers on an explicit retry", async () => {
    vi.useFakeTimers();
    const signals: AbortSignal[] = [];
    const hang = (_url: URL, options: RequestInit) => new Promise((_resolve, reject) => {
      const signal = options.signal!;
      signals.push(signal);
      signal.addEventListener("abort", () => reject(signal.reason), { once: true });
    });
    const fetcher = vi.fn()
      .mockImplementationOnce(hang).mockImplementationOnce(hang).mockImplementationOnce(hang).mockImplementationOnce(hang)
      .mockImplementationOnce(async () => new Response(JSON.stringify({ address: live, stakeAddress: null }), { headers: { "content-type": "application/json" } }));
    vi.stubGlobal("fetch", fetcher);
    render(<AssetOwner chain="cardano" unit={unit} fallback={owner} />);
    expect(screen.getByRole("status")).toHaveTextContent("Checking live owner");
    for (const delay of QUIET_OWNER_RETRY_MS) {
      await act(async () => { await vi.advanceTimersByTimeAsync(10_000); });
      expect(screen.queryByRole("alert")).not.toBeInTheDocument();
      expect(screen.getByRole("status")).toHaveTextContent("Checking live owner");
      await act(async () => { await vi.advanceTimersByTimeAsync(delay); });
    }
    await act(async () => { await vi.advanceTimersByTimeAsync(10_000); });
    expect(signals.every(signal => signal.aborted)).toBe(true);
    expect(fetcher).toHaveBeenCalledTimes(1 + QUIET_OWNER_RETRY_MS.length);
    expect(screen.getByRole("alert")).toHaveTextContent("Live owner unavailable.");
    vi.useRealTimers();
    fireEvent.click(screen.getByRole("button", { name: "Retry owner lookup" }));
    await waitFor(() => expect(screen.getByTestId("asset-owner")).toHaveAttribute("data-value", live));
    expect(screen.queryByRole("status")).not.toBeInTheDocument();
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
    await waitFor(() => expect(screen.getByTestId("asset-owner")).toHaveAttribute("data-value", stakeAddressFrom(owner)));
    expect(screen.getByText("Indexed seller")).toBeInTheDocument();
    unmount();
  });
});
