"use client";

import { useVirtualizer } from "@tanstack/react-virtual";
import { useEffect, useLayoutEffect, useRef, useState, type ReactNode, type RefObject } from "react";
import { useViewportFillHeight } from "@/lib/viewport-fill-height";

const VIEWPORT = { width: 1280, height: 720 };
const GRID_HEIGHT = "min(70dvh, 52rem)";
const LIST_HEIGHT = "min(32rem, 60dvh)";

function useColumnCount(min: number, mid: number, max: number) {
  const [cols, setCols] = useState(min);
  useEffect(() => {
    const update = () => {
      if (window.matchMedia("(min-width: 1024px)").matches) setCols(max);
      else if (window.matchMedia("(min-width: 640px)").matches) setCols(mid);
      else setCols(min);
    };
    update();
    window.addEventListener("resize", update);
    return () => window.removeEventListener("resize", update);
  }, [min, mid, max]);
  return cols;
}

function measuredScroller(ref: RefObject<HTMLDivElement | null>): HTMLDivElement | null {
  const el = ref.current;
  if (!el || el.clientHeight < 64) return null;
  return el;
}

/** Real row box, or the estimate when layout has not produced a height yet (jsdom). */
function rowHeight(element: Element, fallback: number): number {
  const height = element instanceof HTMLElement ? element.offsetHeight : 0;
  return height > 0 ? height : fallback;
}

export function VirtualGrid<T>({
  items,
  getKey,
  render,
  estimateRowHeight,
  columns = { min: 2, mid: 3, max: 4 },
  empty,
  height = GRID_HEIGHT,
  fill = false,
  onEndReached,
}: {
  items: T[];
  getKey: (item: T) => string;
  render: (item: T, index: number) => ReactNode;
  estimateRowHeight: number;
  columns?: { min: number; mid: number; max: number };
  empty?: ReactNode;
  height?: string;
  fill?: boolean;
  onEndReached?: () => void;
}) {
  const cols = useColumnCount(columns.min, columns.mid, columns.max);
  const scrollerRef = useRef<HTMLDivElement>(null);
  // Empty results unmount the scroller; reattach its sizing observer when it returns.
  const fillHeight = useViewportFillHeight(scrollerRef, fill && items.length > 0);
  const resolvedHeight = fill
    ? fillHeight != null
      ? `${fillHeight}px`
      : GRID_HEIGHT
    : height;
  const rows = Math.max(Math.ceil(items.length / cols), 0);
  // eslint-disable-next-line react-hooks/incompatible-library -- @tanstack/react-virtual
  const virtualizer = useVirtualizer({
    count: rows,
    getScrollElement: () => measuredScroller(scrollerRef),
    estimateSize: () => estimateRowHeight,
    measureElement: (element) => rowHeight(element, estimateRowHeight),
    overscan: 3,
    initialRect: VIEWPORT,
  });

  useLayoutEffect(() => {
    const root = scrollerRef.current;
    if (!root) return;
    virtualizer.measure();
    for (const node of root.querySelectorAll<HTMLElement>("[data-index]")) {
      virtualizer.measureElement(node);
    }
  }, [cols, virtualizer, fillHeight]);

  const lastRow = virtualizer.getVirtualItems().at(-1)?.index ?? -1;
  useEffect(() => {
    if (items.length > 0 && lastRow >= rows - 2) onEndReached?.();
  }, [items.length, lastRow, rows, onEndReached]);

  if (items.length === 0) return <>{empty}</>;

  const virtualRows = virtualizer.getVirtualItems();
  let mounted = 0;
  for (const row of virtualRows) {
    mounted += Math.min(cols, items.length - row.index * cols);
  }

  return (
    <div
      ref={scrollerRef}
      data-testid="virtual-grid"
      data-total={items.length}
      data-mounted={mounted}
      className="overflow-y-auto overflow-x-hidden [overflow-anchor:none]"
      style={{ height: resolvedHeight }}
    >
      <div className="relative w-full" style={{ height: virtualizer.getTotalSize() }}>
        {virtualRows.map((row) => {
          const start = row.index * cols;
          const slice = items.slice(start, start + cols);
          return (
            <div
              key={row.key}
              data-index={row.index}
              ref={virtualizer.measureElement}
              className="absolute top-0 left-0 grid w-full gap-3 pb-3"
              style={{
                transform: `translateY(${row.start}px)`,
                gridTemplateColumns: `repeat(${cols}, minmax(0, 1fr))`,
              }}
            >
              {slice.map((item, i) => (
                <div key={getKey(item)}>{render(item, start + i)}</div>
              ))}
            </div>
          );
        })}
      </div>
    </div>
  );
}

export function VirtualList<T>({
  items,
  getKey,
  render,
  estimateRowHeight = 72,
  empty,
  height = LIST_HEIGHT,
  onEndReached,
}: {
  items: T[];
  getKey: (item: T) => string;
  render: (item: T, index: number) => ReactNode;
  estimateRowHeight?: number;
  empty?: ReactNode;
  height?: string;
  onEndReached?: () => void;
}) {
  const scrollerRef = useRef<HTMLDivElement>(null);
  // eslint-disable-next-line react-hooks/incompatible-library -- @tanstack/react-virtual
  const virtualizer = useVirtualizer({
    count: items.length,
    getScrollElement: () => measuredScroller(scrollerRef),
    estimateSize: () => estimateRowHeight,
    measureElement: (element) => rowHeight(element, estimateRowHeight),
    overscan: 6,
    initialRect: VIEWPORT,
  });

  const lastRow = virtualizer.getVirtualItems().at(-1)?.index ?? -1;
  useEffect(() => {
    if (items.length > 0 && lastRow >= items.length - 3) onEndReached?.();
  }, [items.length, lastRow, onEndReached]);

  if (items.length === 0) return <>{empty}</>;

  const virtualRows = virtualizer.getVirtualItems();

  return (
    <div
      ref={scrollerRef}
      data-testid="virtual-list"
      data-total={items.length}
      data-mounted={virtualRows.length}
      className="overflow-y-auto overflow-x-hidden [overflow-anchor:none]"
      style={{ height }}
    >
      <div className="relative w-full" style={{ height: virtualizer.getTotalSize() }}>
        {virtualRows.map((row) => {
          const item = items[row.index];
          if (!item) return null;
          return (
            <div
              key={getKey(item)}
              data-index={row.index}
              ref={virtualizer.measureElement}
              className="absolute top-0 left-0 w-full"
              style={{ transform: `translateY(${row.start}px)` }}
            >
              {render(item, row.index)}
            </div>
          );
        })}
      </div>
    </div>
  );
}
