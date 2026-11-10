import { useCallback, useEffect, useRef, type KeyboardEvent } from "react";

// Focus follows explicit selections, not background observation refreshes.
export function useInspector(
  selection: string,
  fallback: string,
  onClose: () => void,
  focusSelection = true,
) {
  const heading = useRef<HTMLHeadingElement>(null);
  const origin = useRef<HTMLElement | null>(null);
  useEffect(() => {
    if (!selection) return;
    const active = document.activeElement;
    if (
      active instanceof HTMLElement &&
      active.matches("button,a,input,select,[tabindex='0']") &&
      !active.closest("[data-inspector]")
    )
      origin.current = active;
    if (focusSelection) heading.current?.focus();
  }, [selection, focusSelection]);
  function close() {
    onClose();
    requestAnimationFrame(() => {
      const target =
        origin.current?.isConnected &&
        !origin.current.closest("details:not([open]),[hidden]")
          ? origin.current
          : document.querySelector<HTMLElement>(fallback);
      if (target) {
        if (!target.matches("button,a,input,select,[tabindex]"))
          target.tabIndex = -1;
        target.focus();
      }
    });
  }
  function onKeyDown(event: KeyboardEvent<HTMLElement>) {
    if (event.key === "Escape" && selection) {
      event.preventDefault();
      event.stopPropagation();
      close();
    }
  }
  const setHeading = useCallback((element: HTMLHeadingElement | null) => {
    heading.current = element;
  }, []);
  return { heading: setHeading, close, onKeyDown };
}
