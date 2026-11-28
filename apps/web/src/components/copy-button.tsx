"use client";

import { Copy, Check } from "lucide-react";
import { Button } from "@/components/ui/button";
import { useRef, useState } from "react";

function copyTextSync(text: string): boolean {
  try {
    const el = document.createElement("textarea");
    el.value = text;
    el.setAttribute("readonly", "");
    el.style.cssText = "position:fixed;left:-9999px;top:0;opacity:0";
    document.body.appendChild(el);
    el.focus();
    el.select();
    const ok = document.execCommand("copy");
    document.body.removeChild(el);
    return ok;
  } catch {
    return false;
  }
}

export async function writeClipboard(text: string): Promise<boolean> {
  if (copyTextSync(text)) return true;
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    return false;
  }
}

export function CopyButton({
  value,
  label = "Copy",
  copiedLabel = "Copied",
  ariaLabel,
  testId,
  iconOnly = false,
}: {
  value: string;
  label?: string;
  copiedLabel?: string;
  ariaLabel?: string;
  testId?: string;
  iconOnly?: boolean;
}) {
  const [copied, setCopied] = useState(false);
  const [busy, setBusy] = useState(false);
  const busyRef = useRef(false);

  async function handleCopy(): Promise<void> {
    if (busyRef.current) return;
    busyRef.current = true;
    setBusy(true);
    try {
      const ok = await writeClipboard(value);
      if (!ok) {
        busyRef.current = false;
        setBusy(false);
        return;
      }
      setCopied(true);
      window.setTimeout(() => {
        setCopied(false);
        busyRef.current = false;
        setBusy(false);
      }, 1600);
    } catch {
      setCopied(false);
      busyRef.current = false;
      setBusy(false);
    }
  }

  const copy = () => {
    void handleCopy();
  };
  return (
    <Button
      type="button"
      data-testid={testId}
      className="btn-inline shrink-0 px-2 py-0.5 text-[11px] disabled:opacity-40"
      aria-label={copied ? copiedLabel : (ariaLabel ?? label)}
      disabled={busy}
      onClick={(event) => {
        event.stopPropagation();
        copy();
      }}
    >
      {copied ? <Check className="size-3 shrink-0" aria-hidden="true" /> : <Copy className="size-3 shrink-0" aria-hidden="true" />}
      {iconOnly ? null : copied ? copiedLabel : label}
    </Button>
  );
}
