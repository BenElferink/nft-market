import type { KeyboardEvent } from "react";

/** Shared horizontal choice navigation. Disabled choices never receive focus. */
export function choiceKeyboard(event: KeyboardEvent<HTMLElement>) {
  const keys = [
    "ArrowRight",
    "ArrowLeft",
    "ArrowDown",
    "ArrowUp",
    "Home",
    "End",
  ];
  if (!keys.includes(event.key)) return;
  const items = [
    ...event.currentTarget.querySelectorAll<HTMLButtonElement>(
      'button[role="radio"]:not(:disabled), button[role="tab"]:not(:disabled)',
    ),
  ];
  if (!items.length) return;
  const index = items.indexOf(document.activeElement as HTMLButtonElement);
  const next =
    event.key === "Home"
      ? 0
      : event.key === "End"
        ? items.length - 1
        : (index +
            (event.key === "ArrowRight" || event.key === "ArrowDown" ? 1 : -1) +
            items.length) %
          items.length;
  event.preventDefault();
  items[next].focus();
  items[next].click();
}
