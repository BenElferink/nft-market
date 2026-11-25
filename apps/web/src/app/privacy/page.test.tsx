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
it("marks every fact the operator must supply", () => {
  render(<PrivacyPage />);
  const marked = [...document.querySelectorAll("[data-placeholder]")].map(el => el.textContent);
  expect(marked).toEqual(expect.arrayContaining(["[LEGAL ENTITY NAME]", "[CONTACT EMAIL]", "[EFFECTIVE DATE]"]));
});
it("is indexable with a canonical URL", async () => {
  const metadata = await generateMetadata();
  expect(metadata.title).toBe("Privacy policy");
  expect(metadata.robots).toBeUndefined();
  expect(metadata.alternates?.canonical).toBe("https://aggro.pro/privacy");
});
