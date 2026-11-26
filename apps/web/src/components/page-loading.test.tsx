import { afterEach, expect, it } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { PageLoading as Loading } from "./page-loading";

afterEach(cleanup);
it("exposes the page skeleton as a named loading status", () => {
  render(<Loading />);
  expect(screen.getByRole("status", { name: "Loading page" })).toHaveAttribute("aria-busy", "true");
});
