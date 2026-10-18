"use client";

import * as Dialog from "@radix-ui/react-dialog";
import { useRef, type ReactNode, type RefObject } from "react";
import { Button } from "@/components/ui/button";
import { X } from "lucide-react";

export function Drawer({
  open,
  onClose,
  title,
  kicker,
  children,
  toolbar,
  footer,
  testId,
  wide = false,
  elevated = false,
  fill = false,
  returnFocusRef,
}: {
  open: boolean;
  onClose: () => void;
  title: string;
  kicker?: string;
  children: ReactNode;
  toolbar?: ReactNode;
  footer?: ReactNode;
  testId?: string;
  wide?: boolean;
  elevated?: boolean;
  fill?: boolean;
  returnFocusRef?: RefObject<HTMLElement | null>;
}) {
  const previousFocus = useRef<HTMLElement | null>(null);
  return (
    <Dialog.Root open={open} onOpenChange={(nextOpen) => !nextOpen && onClose()}>
      <Dialog.Portal>
        <Dialog.Overlay
          className={`drawer-scrim fixed inset-0 ${elevated ? "z-[88]" : "z-[85]"} bg-black/45 backdrop-blur-sm`}
        />
        <Dialog.Content
          onOpenAutoFocus={() => {
            previousFocus.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
          }}
          onCloseAutoFocus={event => {
            const target = returnFocusRef?.current ?? previousFocus.current;
            if (target?.isConnected) {
              event.preventDefault();
              target.focus();
            }
          }}
          aria-modal="true"
          data-testid={testId}
          className={`drawer-panel fixed inset-y-0 right-0 ${elevated ? "z-[92]" : "z-[90]"} flex ${wide ? "w-[min(100%,42rem)]" : "w-[min(100%,28rem)]"} flex-col border-l border-border shadow-[0_12px_36px_-24px_rgba(0,0,0,0.32)] focus:outline-none`}
        >
          <div
            data-testid="drawer-header"
            className="drawer-header flex shrink-0 items-start justify-between gap-3 border-b border-border px-5 py-4 backdrop-blur-[28px]"
          >
            <div>
              {kicker ? <p className="text-[11px] uppercase tracking-[0.18em] text-muted">{kicker}</p> : null}
              <Dialog.Title className="text-xl font-semibold tracking-tight">
                {title}
              </Dialog.Title>
            </div>
            <Dialog.Close asChild>
              <Button
                type="button"
                className="h-9 rounded-full px-3 text-sm"
                aria-label="Close drawer"
              >
                <X aria-hidden="true" />
                Close
              </Button>
            </Dialog.Close>
          </div>
          <div className="drawer-body flex min-h-0 flex-1 flex-col overflow-hidden backdrop-blur-[28px]">
            {toolbar ? <div className="border-b border-border px-3 py-2">{toolbar}</div> : null}
            <div
              className={
                fill
                  ? "flex min-h-0 flex-1 flex-col overflow-hidden p-4"
                  : "flex-1 overflow-y-auto p-4"
              }
            >
              {children}
            </div>
            {footer ? (
              <div data-testid="drawer-footer" className="drawer-footer border-t border-border p-4">
                {footer}
              </div>
            ) : null}
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
