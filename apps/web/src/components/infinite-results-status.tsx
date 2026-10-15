export function InfiniteResultsStatus({ loading, error, retry }: { loading: boolean; error: string; retry: () => void }) {
  if (error) return <div role="alert" className="flex items-center gap-3 text-sm text-danger">{error}<button type="button" className="btn-ghost px-3 py-2" onClick={retry}>Retry</button></div>;
  return loading ? <p role="status" className="text-sm text-muted">Loading results…</p> : null;
}
