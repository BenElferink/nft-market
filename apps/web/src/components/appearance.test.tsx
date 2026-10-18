import { afterEach, describe, expect, it, vi } from "vitest";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
} from "@testing-library/react";
import {
  AMBIENCE_STORAGE_KEY,
  AppearanceSwitch,
  useAmbience,
} from "./appearance";

function Observer() {
  return <output>{useAmbience() ? "enabled" : "disabled"}</output>;
}

afterEach(() => {
  vi.restoreAllMocks();
  localStorage.clear();
  act(() => window.dispatchEvent(new StorageEvent("storage")));
  cleanup();
});

describe("Appearance", () => {
  it("updates every subscriber and persists an explicit preference", () => {
    render(
      <>
        <AppearanceSwitch />
        <Observer />
      </>,
    );
    const toggle = screen.getByRole("button", {
      name: /interactive ambience/i,
    });
    expect(toggle).toHaveAttribute("aria-pressed", "true");
    fireEvent.click(toggle);
    expect(toggle).toHaveAttribute("aria-pressed", "false");
    expect(screen.getByRole("status")).toHaveTextContent("disabled");
    expect(localStorage.getItem(AMBIENCE_STORAGE_KEY)).toBe("off");
    fireEvent.click(toggle);
    expect(toggle).toHaveAttribute("aria-pressed", "true");
  });
  it("honors changes from another tab", () => {
    render(<AppearanceSwitch />);
    localStorage.setItem(AMBIENCE_STORAGE_KEY, "off");
    act(() =>
      window.dispatchEvent(
        new StorageEvent("storage", { key: AMBIENCE_STORAGE_KEY }),
      ),
    );
    expect(screen.getByRole("button")).toHaveAttribute("aria-pressed", "false");
  });
  it("can still turn effects off when storage is denied", () => {
    vi.spyOn(localStorage, "getItem").mockImplementation(() => {
      throw new Error("denied");
    });
    vi.spyOn(localStorage, "setItem").mockImplementation(() => {
      throw new Error("denied");
    });
    render(
      <>
        <AppearanceSwitch />
        <Observer />
      </>,
    );
    fireEvent.click(screen.getByRole("button"));
    expect(screen.getByRole("button")).toHaveAttribute("aria-pressed", "false");
    expect(screen.getByRole("status")).toHaveTextContent("disabled");
  });
});
