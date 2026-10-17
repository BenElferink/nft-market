import { act, render } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { POLL_MS } from "@/lib/types";
import { pollFailed, pollReady, usePolledGet } from "@/lib/poll";

describe("poll state", () => {
  it("keeps the last payload visible when a later refresh fails", () => {
    const ready = pollReady({ cpu: 5 }, 10);
    expect(pollFailed(ready, "Request failed (500)")).toMatchObject({ status: "stale", data: { cpu: 5 } });
    expect(pollFailed({ status: "loading", data: null, error: null, updatedAt: null }, "down").status).toBe("error");
  });

  it("requests again about every 10 seconds with credentials", async () => {
    vi.useFakeTimers();
    const fetchMock = vi.fn<(input: RequestInfo | URL, init?: RequestInit) => Promise<Response>>(
      async () => new Response(JSON.stringify({ ok: true }), { status: 200, headers: { "Content-Type": "application/json" } }),
    );
    vi.stubGlobal("fetch", fetchMock);

    function Probe() {
      usePolledGet(true, "/api/cluster", (value) => value, () => {});
      return <p>Probe</p>;
    }

    render(<Probe />);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(fetchMock.mock.calls[0]?.[1]).toMatchObject({ credentials: "include", cache: "no-store" });

    await act(async () => {
      await vi.advanceTimersByTimeAsync(POLL_MS);
    });
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });
});
