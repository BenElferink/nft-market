"use client";

import { usePathname } from "next/navigation";
import { useEffect, useState } from "react";

function internalNavTarget(anchor: HTMLAnchorElement, pathname: string): boolean {
  if (anchor.target === "_blank") return false;
  if (!anchor.href) return false;
  const url = new URL(anchor.href, window.location.href);
  if (url.origin !== window.location.origin) return false;
  if (url.pathname === pathname && url.search === window.location.search) return false;
  return true;
}

export function NavProgress() {
  const pathname = usePathname();
  const [seenPathname, setSeenPathname] = useState(pathname);
  const [pendingPath, setPendingPath] = useState<string | null>(null);

  if (pathname !== seenPathname) {
    setSeenPathname(pathname);
    setPendingPath(null);
  }

  useEffect(() => {
    // mousedown starts the bar early for pointers; click covers keyboard activation, which has no mousedown.
    function onActivate(event: MouseEvent) {
      if (event.button !== 0) return;
      if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
      const anchor = (event.target as Element | null)?.closest("a");
      if (!(anchor instanceof HTMLAnchorElement)) return;
      if (!internalNavTarget(anchor, pathname)) return;
      setPendingPath(new URL(anchor.href, window.location.href).pathname);
    }

    document.addEventListener("mousedown", onActivate, true);
    document.addEventListener("click", onActivate, true);
    return () => {
      document.removeEventListener("mousedown", onActivate, true);
      document.removeEventListener("click", onActivate, true);
    };
  }, [pathname]);

  if (pendingPath === null) return null;

  return (
    <div
      className="nav-progress"
      role="progressbar"
      aria-label="Loading page"
      aria-busy="true"
    />
  );
}
