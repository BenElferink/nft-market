import { afterEach, expect, it } from "vitest";
import { cleanup, render, screen, within } from "@testing-library/react";
import PrivacyPage, { generateMetadata } from "./page";

afterEach(cleanup);

it("renders the policy with a summary, contents and every named provider", () => {
  render(<PrivacyPage />);
  expect(screen.getByRole("heading", { level: 1, name: "Privacy policy" })).toBeInTheDocument();
  expect(screen.getByRole("complementary", { name: "Summary" })).toBeInTheDocument();
  const contents = within(screen.getByRole("navigation", { name: "Privacy policy contents" }));
  for (const link of contents.getAllByRole("link")) {
    const id = link.getAttribute("href")!.slice(1);
    expect(document.getElementById(id)).not.toBeNull();
  }
  const text = document.body.textContent ?? "";
  for (const name of ["Vercel", "Render", "Amazon Web Services", "Pinata", "nftcdn", "100 days", "aggro-cart", "aggro-favorites", "aggro_theme"]) expect(text).toContain(name);
});
it("names no company or email and points to the project's X account for contact", () => {
  render(<PrivacyPage />);
  const text = document.body.textContent ?? "";
  expect(text).not.toMatch(/\[[A-Z ,]+\]|@[a-z0-9-]+\.[a-z]{2,}/);
  expect(screen.getAllByRole("link", { name: "Aggro on X (@aggro_pro)" })[0]).toHaveAttribute("href", "https://x.com/aggro_pro");
});
it("is indexable with a canonical URL", async () => {
  const metadata = await generateMetadata();
  expect(metadata.title).toBe("Privacy policy");
  expect(metadata.robots).toBeUndefined();
  expect(metadata.alternates?.canonical).toBe("https://aggro.pro/privacy");
});
