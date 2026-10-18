export default function Loading() {
  return (
    <div className="animate-enter space-y-4" role="status" aria-busy="true" aria-label="Loading page">
      <div className="media-skeleton h-6 w-40 rounded-lg" />
      <div className="media-skeleton h-4 w-full max-w-xl rounded-full" />
      <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-4">
        {Array.from({ length: 8 }, (_, index) => (
          <div key={index} className="media-skeleton aspect-square rounded-[20px]" />
        ))}
      </div>
    </div>
  );
}
