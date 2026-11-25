import { afterEach, expect, it } from "vitest";
import { cleanup, render, screen, within } from "@testing-library/react";
import TermsPage, { generateMetadata } from "./page";

afterEach(cleanup);

it("renders the terms with the summary, contents and the privacy link", () => {
  render(<TermsPage />);
  expect(screen.getByRole("heading", { level: 1, name: "Terms of service" })).toBeInTheDocument();
  const summary = within(screen.getByRole("complementary", { name: "Summary" }));
  expect(summary.getByText(/not liable for on-chain security risks or breaches/)).toBeInTheDocument();
  expect(summary.getByText(/any loss of asset value/)).toBeInTheDocument();
  const contents = within(screen.getByRole("navigation", { name: "Terms of service contents" }));
  for (const link of contents.getAllByRole("link")) {
    expect(document.getElementById(link.getAttribute("href")!.slice(1))).not.toBeNull();
  }
  expect(screen.getAllByRole("link", { name: /privacy policy/i }).some(link => link.getAttribute("href") === "/privacy")).toBe(true);
});
it("states the liability limits and keeps the savings clause", () => {
  render(<TermsPage />);
  const text = document.body.textContent ?? "";
  for (const phrase of ["smart-contract bugs or exploits", "wallet or key compromise", "chain or network failures", "third-party marketplaces", "loss of value", "non-custodial", "as is", "To the extent permitted by law"]) expect(text).toContain(phrase);
});
it("marks every fact the operator must supply", () => {
  render(<TermsPage />);
  const marked = [...document.querySelectorAll("[data-placeholder]")].map(el => el.textContent);
  expect(marked).toEqual(expect.arrayContaining(["[LEGAL ENTITY NAME]", "[CONTACT EMAIL]", "[GOVERNING LAW AND JURISDICTION]", "[EFFECTIVE DATE]"]));
});
it("is indexable with a canonical URL", async () => {
  const metadata = await generateMetadata();
  expect(metadata.title).toBe("Terms of service");
  expect(metadata.alternates?.canonical).toBe("https://aggro.pro/terms");
});
