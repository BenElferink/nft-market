"use client";

import { useEffect } from "react";

/** Safari does not focus pointer-clicked buttons. Capture the completed click
 * before React handlers open an overlay, so its focus scope records the actual
 * invoker. Keyboard activation, text inputs and native click behavior stay intact. */
export function PointerActionFocus() {
  useEffect(() => {
    const focusAction = (event: MouseEvent) => {
      if (event.button !== 0 || event.detail === 0 || !(event.target instanceof Element)) return;
      const action = event.target.closest<HTMLElement>('button, input[type="button"], input[type="submit"]');
      if (!action || action.matches(":disabled") || action.getAttribute("aria-disabled") === "true") return;
      action.focus({ preventScroll: true });
    };
    document.addEventListener("click", focusAction, true);
    return () => document.removeEventListener("click", focusAction, true);
  }, []);
  return null;
}
