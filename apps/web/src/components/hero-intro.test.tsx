import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";
import { HeroIntro } from "./hero-intro";

describe("HeroIntro", () => {
  it("renders the live badge, monitor strip, and headline", () => {
    render(<HeroIntro headline="One feed." />);
    expect(screen.getByTestId("hero-intro")).toBeInTheDocument();
    expect(screen.getByText("Live")).toBeInTheDocument();
    expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent(
      "One feed.",
    );
    expect(document.querySelector(".pulse-dot")).toBeInTheDocument();
    expect(screen.getByTestId("live-badge")).toBeInTheDocument();
    expect(document.querySelector(".hero-live-wave")).toBeInTheDocument();
    expect(document.querySelector(".chip-up")).toBeInTheDocument();
  });
});
