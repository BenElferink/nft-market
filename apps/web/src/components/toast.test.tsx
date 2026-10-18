import { afterEach, describe, expect, it } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { ToastProvider, useToast } from "./toast";

afterEach(cleanup);

function Probe({ message, tone }: { message: string; tone?: "ok" | "error" }) {
  const toast = useToast();
  return (
    <button type="button" onClick={() => toast.push(message, tone)}>
      ping
    </button>
  );
}

describe("Toast", () => {
  it("paints success on up and errors on danger", async () => {
    render(
      <ToastProvider>
        <Probe message="Added Alpha to cart" tone="ok" />
      </ToastProvider>,
    );
    fireEvent.click(screen.getByRole("button", { name: "ping" }));
    const ok = await screen.findByTestId("toast");
    expect(ok).toHaveAttribute("data-tone", "ok");
    expect(ok).toHaveAttribute("role", "status");
    expect(ok.className).toContain("text-[var(--up)]");
    expect(ok).toHaveClass("rounded-[20px]", "toast-card");
  });

  it("defaults to an error alert", async () => {
    render(
      <ToastProvider>
        <Probe message="Cart is full" />
      </ToastProvider>,
    );
    fireEvent.click(screen.getByRole("button", { name: "ping" }));
    const err = await screen.findByTestId("toast");
    expect(err).toHaveAttribute("data-tone", "error");
    expect(err).toHaveAttribute("role", "alert");
    expect(err).toHaveClass("text-danger", "toast-card");
  });

  it("stacks more than one toast and can dismiss them", async () => {
    function Dual() {
      const toast = useToast();
      return (
        <button
          type="button"
          onClick={() => {
            toast.ok("First");
            toast.error("Second");
          }}
        >
          ping
        </button>
      );
    }
    render(
      <ToastProvider>
        <Dual />
      </ToastProvider>,
    );
    fireEvent.click(screen.getByRole("button", { name: "ping" }));
    await waitFor(() => expect(screen.getAllByTestId("toast")).toHaveLength(2));
    fireEvent.click(screen.getAllByTestId("toast-dismiss")[0]!);
    await waitFor(() =>
      expect(screen.getAllByTestId("toast").some((node) => node.getAttribute("data-leaving") === "true")).toBe(
        true,
      ),
    );
  });

  it("pins the host above drawers at the top right", async () => {
    render(
      <ToastProvider>
        <Probe message="Pinned" tone="ok" />
      </ToastProvider>,
    );
    fireEvent.click(screen.getByRole("button", { name: "ping" }));
    await screen.findByTestId("toast");
    const host = screen.getByTestId("toast").parentElement;
    expect(host).toHaveClass("fixed", "z-[95]", "top-20", "right-4");
    expect(host).not.toHaveClass("items-center", "inset-x-0");
  });

  it("renders a long unicode message without overflowing the card", async () => {
    const message = `ヒーロー🔥 ${"very-long-token-name-".repeat(8)}`;
    render(
      <ToastProvider>
        <Probe message={message} tone="ok" />
      </ToastProvider>,
    );
    fireEvent.click(screen.getByRole("button", { name: "ping" }));
    const toast = await screen.findByTestId("toast");
    expect(toast.querySelector("p")).toHaveClass("min-w-0", "flex-1");
    expect(toast).toHaveClass("max-w-md");
  });
});
