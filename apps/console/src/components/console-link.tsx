"use client";

import type { MouseEvent, ReactNode } from "react";
import { navigate } from "@/lib/navigate";

export function ConsoleLink({
  href,
  children,
  current,
}: {
  href: string;
  children: ReactNode;
  current?: boolean;
}) {
  function onClick(event: MouseEvent<HTMLAnchorElement>) {
    if (event.defaultPrevented || event.button !== 0) return;
    if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    event.preventDefault();
    navigate(href);
  }

  return (
    <a href={href} aria-current={current ? "page" : undefined} onClick={onClick}>
      {children}
    </a>
  );
}
