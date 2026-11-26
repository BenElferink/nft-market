import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { ActivityDrawer, ActivityToggle } from "./activity-drawer";
import { CartProvider } from "@/lib/cart";
import { CatalogViewProvider } from "@/lib/catalog-view";
import { ToastProvider } from "@/components/toast";
import { publicAPI } from "@/lib/public-api";

vi.mock("next/navigation", () => ({ usePathname: () => "/" }));

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const events = [{ id: "e1", label: "Listed for ₳35", venue: "aggro", ago: "3m ago", at: 1, kind: "list", policyId: "a".repeat(56) }];

function mount() {
  return render(
    <ToastProvider>
      <CartProvider>
        <CatalogViewProvider>
          <ActivityToggle />
          <ActivityDrawer />
        </CatalogViewProvider>
      </CartProvider>
    </ToastProvider>,
  );
}

describe("ActivityDrawer", () => {
  it("reads the global feed only when it opens, showing a skeleton meanwhile", async () => {
    let resolve: (value: never) => void = () => {};
    const spy = vi.spyOn(publicAPI, "activity").mockReturnValue(new Promise((done) => { resolve = done; }) as never);
    mount();
    expect(spy).not.toHaveBeenCalled();
    fireEvent.click(screen.getByTestId("activity-toggle"));
    expect(spy).toHaveBeenCalledTimes(1);
    expect(screen.getByTestId("activity-drawer-loading")).toHaveAttribute("aria-busy", "true");
    resolve(events as never);
    await waitFor(() => expect(screen.queryByTestId("activity-drawer-loading")).not.toBeInTheDocument());
    expect(screen.getByTestId("activity-drawer")).toHaveTextContent("Listed for ₳35");
  });

  it("reuses a fresh read when reopened", async () => {
    const spy = vi.spyOn(publicAPI, "activity").mockResolvedValue(events as never);
    mount();
    fireEvent.click(screen.getByTestId("activity-toggle"));
    await waitFor(() => expect(screen.getByTestId("activity-drawer")).toHaveTextContent("Listed for ₳35"));
    fireEvent.keyDown(document, { key: "Escape" });
    await waitFor(() => expect(screen.queryByTestId("activity-drawer")).not.toBeInTheDocument());
    fireEvent.click(screen.getByTestId("activity-toggle"));
    await waitFor(() => expect(screen.getByTestId("activity-drawer")).toHaveTextContent("Listed for ₳35"));
    expect(spy).toHaveBeenCalledTimes(1);
  });

  it("shows a retryable error when the read fails", async () => {
    const spy = vi.spyOn(publicAPI, "activity").mockRejectedValueOnce(new Error("down")).mockResolvedValue(events as never);
    mount();
    fireEvent.click(screen.getByTestId("activity-toggle"));
    await waitFor(() => expect(screen.getByTestId("activity-drawer-error")).toHaveAttribute("role", "alert"));
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    await waitFor(() => expect(screen.getByTestId("activity-drawer")).toHaveTextContent("Listed for ₳35"));
    expect(spy).toHaveBeenCalledTimes(2);
  });
});
