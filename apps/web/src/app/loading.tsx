export default function Loading() {
  return (
    <div className="animate-enter space-y-5" role="status" aria-busy="true" aria-label="Loading page">
      <div className="media-skeleton h-8 w-40 rounded-full" />
      <div className="media-skeleton h-4 w-full max-w-xl rounded-full" />
      <div className="media-skeleton h-4 w-2/3 max-w-md rounded-full" />
      <div className="mt-8 grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
        {Array.from({ length: 6 }, (_, index) => (
          <div key={index} className="media-skeleton h-36 rounded-2xl" />
        ))}
      </div>
    </div>
  );
}
