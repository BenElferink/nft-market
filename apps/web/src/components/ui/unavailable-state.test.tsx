import { afterEach, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { UnavailableState } from "./unavailable-state";

const refresh = vi.hoisted(() => vi.fn());
vi.mock("next/navigation", () => ({ useRouter: () => ({ refresh }) }));
afterEach(() => {
  cleanup();
  refresh.mockClear();
});

it("keeps the unavailable state explicit and refreshes server data on retry", () => {
  render(<UnavailableState title="The market could not be loaded" />);
  expect(screen.getByRole("alert")).toHaveTextContent("could not be loaded");
  fireEvent.click(screen.getByRole("button", { name: "Try again" }));
  expect(refresh).toHaveBeenCalledOnce();
  expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent(
    "could not be loaded",
  );
});
