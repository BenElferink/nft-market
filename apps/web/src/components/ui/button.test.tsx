import { afterEach, expect, it } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { Button, IconButton, IconLink } from "./button";

afterEach(cleanup);

it("gives icon actions an accessible name, native semantics and the shared 44px target", () => {
  render(<IconButton label="Search"><svg aria-hidden="true" className="size-[18px]" /></IconButton>);
  const button = screen.getByRole("button", { name: "Search" });
  expect(button).toHaveAttribute("type", "button");
  expect(button).toHaveClass("size-11", "min-h-11", "min-w-11", "rounded-[var(--radius-control)]");
  expect(button.querySelector("svg")).toHaveClass("size-[18px]");
});

it("preserves disabled behavior and explicit form submission", () => {
  let clicks = 0;
  render(<><Button disabled onClick={() => clicks++}>Unavailable</Button><Button type="submit" variant="primary">Continue</Button></>);
  fireEvent.click(screen.getByRole("button", { name: "Unavailable" }));
  expect(clicks).toBe(0);
  expect(screen.getByRole("button", { name: "Continue" })).toHaveAttribute("type", "submit");
});

it("keeps icon destinations as named links with the same comfortable target", () => {
  render(<IconLink href="https://x.com/aggro_pro" label="Aggro on X"><svg aria-hidden="true" /></IconLink>);
  const link = screen.getByRole("link", { name: "Aggro on X" });
  expect(link).toHaveAttribute("href", "https://x.com/aggro_pro");
  expect(link).toHaveClass("size-11", "min-h-11", "min-w-11", "rounded-[var(--radius-control)]");
  expect(screen.queryByRole("button")).not.toBeInTheDocument();
});
