"use client";

import { useWindowVirtualizer } from "@tanstack/react-virtual";
import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";

const GRID_VIRTUALIZE_AT = 32;
const LIST_VIRTUALIZE_AT = 40;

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
  const cols = useColumnCount(columns.min, columns.mid, columns.max);
  const listRef = useRef<HTMLDivElement>(null);
  const [scrollMargin, setScrollMargin] = useState(0);
  const rows = Math.max(Math.ceil(items.length / cols), 0);

  useLayoutEffect(() => {
    setScrollMargin(listRef.current?.offsetTop ?? 0);
  }, [items.length, cols, rows]);

  const virtualizer = useWindowVirtualizer({
    count: items.length > GRID_VIRTUALIZE_AT ? rows : 0,
    estimateSize: () => estimateRowHeight,
    overscan: 8,
    scrollMargin,
  });

  if (items.length === 0) return <>{empty}</>;

  if (items.length <= GRID_VIRTUALIZE_AT) {
    return (
      <div
        data-testid="virtual-grid"
        className="grid gap-3"
        style={{ gridTemplateColumns: `repeat(${cols}, minmax(0, 1fr))` }}
      >
        {items.map((item, i) => (
          <div key={getKey(item)}>{render(item, i)}</div>
        ))}
      </div>
    );
  }

  return (
    <div ref={listRef} data-testid="virtual-grid" className="relative w-full" style={{ height: virtualizer.getTotalSize() }}>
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
  const listRef = useRef<HTMLDivElement>(null);
  const [scrollMargin, setScrollMargin] = useState(0);

  useLayoutEffect(() => {
    setScrollMargin(listRef.current?.offsetTop ?? 0);
  }, [items.length]);

  const virtualizer = useWindowVirtualizer({
    count: items.length > LIST_VIRTUALIZE_AT ? items.length : 0,
    estimateSize: () => estimateRowHeight,
    overscan: 12,
    scrollMargin,
  });

  if (items.length === 0) return <>{empty}</>;

  if (items.length <= LIST_VIRTUALIZE_AT) {
    return (
      <div data-testid="virtual-list">
        {items.map((item, i) => (
          <div key={getKey(item)}>{render(item, i)}</div>
        ))}
      </div>
    );
  }

  return (
    <div ref={listRef} data-testid="virtual-list" className="relative w-full" style={{ height: virtualizer.getTotalSize() }}>
      {virtualizer.getVirtualItems().map((row) => (
        <div
          key={row.key}
          data-index={row.index}
          ref={virtualizer.measureElement}
          className="absolute top-0 left-0 w-full"
          style={{ transform: `translateY(${row.start - virtualizer.options.scrollMargin}px)` }}
        >
          {render(items[row.index], row.index)}
        </div>
      ))}
    </div>
  );
}
