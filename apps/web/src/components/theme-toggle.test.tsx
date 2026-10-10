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
    expect(group).toHaveClass("rounded-full", "border");
    expect(screen.getByRole("radio", { name: "System" })).toHaveAttribute("data-theme-option", "system");
    expect(screen.getByRole("radio", { name: "Dark" })).toHaveAttribute("data-theme-option", "dark");
    expect(screen.getByRole("radio", { name: "Light" })).toHaveAttribute("data-theme-option", "light");
    fireEvent.click(screen.getByRole("radio", { name: "Dark" }));
    expect(screen.getByRole("radio", { name: "Dark" })).toHaveClass("bg-accent", "text-accent-ink");
    expect(screen.getByRole("radio", { name: "Light" })).toHaveClass("text-muted");
  });
});
