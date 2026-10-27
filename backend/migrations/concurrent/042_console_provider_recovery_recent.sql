CREATE INDEX CONCURRENTLY IF NOT EXISTS console_provider_recovery_recent ON public.provider_session_recovery_episodes((resolved_at IS NULL) DESC,updated_at DESC,id DESC);
