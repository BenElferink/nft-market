export function TopCollectionsSkeleton() {
  return (
    <section aria-busy="true" aria-label="Loading top collections" className="space-y-4">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
        <div className="min-w-0 space-y-2">
          <div className="media-skeleton h-7 w-44 rounded-full" />
          <div className="media-skeleton h-4 w-72 max-w-full rounded-full" />
        </div>
        <div className="flex gap-2">
          <div className="media-skeleton h-11 w-11 rounded-full" />
        </div>
      </div>
      <ol className="collection-leaderboard">
        {Array.from({ length: 10 }, (_, index) => (
          <li
            key={index}
            className="media-skeleton h-24 rounded-2xl sm:h-[4.25rem]"
          />
        ))}
      </ol>
    </section>
  );
}

export function AllCollectionsSkeleton() {
  return (
    <section
      data-testid="all-collections"
      aria-busy="true"
      aria-label="Loading all collections"
      className="space-y-4"
    >
      <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
        <div className="min-w-0 space-y-2">
          <div className="media-skeleton h-7 w-40 rounded-full" />
          <div className="media-skeleton h-4 w-80 max-w-full rounded-full" />
        </div>
        <div className="media-skeleton h-9 w-9 rounded-full" />
      </div>
      <div className="media-skeleton h-10 w-full max-w-md rounded-xl" />
      <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4">
        {Array.from({ length: 8 }, (_, index) => (
          <div key={index} className="media-skeleton h-64 rounded-2xl" />
        ))}
      </div>
    </section>
  );
}
