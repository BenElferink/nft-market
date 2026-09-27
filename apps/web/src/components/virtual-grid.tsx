"use client";

import { useWindowVirtualizer } from "@tanstack/react-virtual";
import { useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore, type ReactNode } from "react";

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

function subscribeMounted() {
  return () => {};
}

function useMounted() {
  return useSyncExternalStore(subscribeMounted, () => true, () => false);
}

export function VirtualGrid<T>({
  items,
  getKey,
  render,
  estimateRowHeight,
  columns = { min: 2, mid: 3, max: 4 },
  empty,
}: {
  items: T[];
  getKey: (item: T) => string;
  render: (item: T, index: number) => ReactNode;
  estimateRowHeight: number;
  columns?: { min: number; mid: number; max: number };
  empty?: ReactNode;
  maxHeightClass?: string;
}) {
  const mounted = useMounted();
  const cols = useColumnCount(columns.min, columns.mid, columns.max);
  const listRef = useRef<HTMLDivElement>(null);
  const [scrollMargin, setScrollMargin] = useState(0);
  const rows = Math.max(Math.ceil(items.length / cols), 0);

  useLayoutEffect(() => {
    setScrollMargin(listRef.current?.offsetTop ?? 0);
  }, [items.length, cols, rows, mounted]);

  const virtualizer = useWindowVirtualizer({
    count: mounted ? rows : 0,
    estimateSize: () => estimateRowHeight,
    overscan: 8,
    scrollMargin,
    initialRect: { width: 1280, height: 900 },
  });

  if (items.length === 0) return <>{empty}</>;

  const height = mounted ? virtualizer.getTotalSize() : rows * estimateRowHeight;

  return (
    <div ref={listRef} data-testid="virtual-grid" className="relative w-full" style={{ height }}>
      {virtualizer.getVirtualItems().map((row) => {
        const start = row.index * cols;
        const slice = items.slice(start, start + cols);
        return (
          <div
            key={row.key}
            data-index={row.index}
            ref={virtualizer.measureElement}
            className="absolute top-0 left-0 grid w-full gap-3 pb-3"
            style={{
              transform: `translateY(${row.start - virtualizer.options.scrollMargin}px)`,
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
  );
}

export function VirtualList<T>({
  items,
  getKey,
  render,
  estimateRowHeight = 72,
  empty,
}: {
  items: T[];
  getKey: (item: T) => string;
  render: (item: T, index: number) => ReactNode;
  estimateRowHeight?: number;
  empty?: ReactNode;
  maxHeightClass?: string;
}) {
  const mounted = useMounted();
  const listRef = useRef<HTMLDivElement>(null);
  const [scrollMargin, setScrollMargin] = useState(0);

  useLayoutEffect(() => {
    setScrollMargin(listRef.current?.offsetTop ?? 0);
  }, [items.length, mounted]);

  const virtualizer = useWindowVirtualizer({
    count: mounted ? items.length : 0,
    estimateSize: () => estimateRowHeight,
    overscan: 12,
    scrollMargin,
    initialRect: { width: 1280, height: 900 },
  });

  if (items.length === 0) return <>{empty}</>;

  const height = mounted ? virtualizer.getTotalSize() : items.length * estimateRowHeight;

  return (
    <div ref={listRef} data-testid="virtual-list" className="relative w-full" style={{ height }}>
      {virtualizer.getVirtualItems().map((row) => {
        const item = items[row.index];
        if (!item) return null;
        return (
          <div
            key={getKey(item)}
            data-index={row.index}
            ref={virtualizer.measureElement}
            className="absolute top-0 left-0 w-full"
            style={{ transform: `translateY(${row.start - virtualizer.options.scrollMargin}px)` }}
          >
            {render(item, row.index)}
          </div>
        );
      })}
    </div>
  );
}
