import { afterEach, describe, expect, it } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { ThemeProvider } from "next-themes";
import { ThemeToggle } from "./theme-toggle";
import { THEME_STORAGE_KEY } from "@aggro/types";

afterEach(() => {
  cleanup();
  localStorage.clear();
});

describe("ThemeToggle", () => {
  it("persists a manual light choice", async () => {
    render(
      <ThemeProvider attribute="class" defaultTheme="system" storageKey={THEME_STORAGE_KEY} enableSystem>
        <ThemeToggle />
      </ThemeProvider>,
    );
    fireEvent.click(screen.getByRole("radio", { name: "Light" }));
    expect(localStorage.getItem(THEME_STORAGE_KEY)).toBe("light");
  });

  it("paints the selected option with accent ink", () => {
    render(
      <ThemeProvider attribute="class" defaultTheme="system" storageKey={THEME_STORAGE_KEY} enableSystem>
        <ThemeToggle />
      </ThemeProvider>,
    );
    const group = screen.getByRole("radiogroup", { name: "Color mode" });
    expect(group).toHaveClass("rounded-[var(--radius-control)]", "border");
    expect(screen.getByRole("radio", { name: "System" })).toHaveAttribute("data-theme-option", "system");
    expect(screen.getByRole("radio", { name: "Dark" })).toHaveAttribute("data-theme-option", "dark");
    expect(screen.getByRole("radio", { name: "Light" })).toHaveAttribute("data-theme-option", "light");
    fireEvent.click(screen.getByRole("radio", { name: "Dark" }));
    expect(screen.getByRole("radio", { name: "Dark" })).toHaveClass("bg-accent", "text-accent-ink");
    expect(screen.getByRole("radio", { name: "Light" })).toHaveClass("text-muted");
  });
});

it("uses arrow keys to select and persist a theme with one tab stop", () => {
  render(<ThemeProvider attribute="class" defaultTheme="system" storageKey={THEME_STORAGE_KEY} enableSystem><ThemeToggle /></ThemeProvider>);
  const system = screen.getByRole("radio", { name: "System" });
  const dark = screen.getByRole("radio", { name: "Dark" });
  system.focus();
  expect(system).toHaveAttribute("tabindex", "0");
  expect(dark).toHaveAttribute("tabindex", "-1");
  fireEvent.keyDown(system, { key: "ArrowRight" });
  expect(dark).toHaveFocus();
  expect(localStorage.getItem(THEME_STORAGE_KEY)).toBe("dark");
  fireEvent.keyDown(dark, { key: "End" });
  expect(screen.getByRole("radio", { name: "Light" })).toHaveFocus();
});
