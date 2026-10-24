CREATE INDEX CONCURRENTLY IF NOT EXISTS console_archive_batches_observed ON public.evidence_archive_batches(created_at DESC,id);
