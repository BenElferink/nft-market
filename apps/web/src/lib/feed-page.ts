/** One page of a cursor feed: the rows, and the opaque cursor of the next page (null at the end). */
export type CursorPage<T> = { items: T[]; nextCursor: string | null };
