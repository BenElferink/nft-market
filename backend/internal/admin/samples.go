package admin

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
)

const sampleInterval = 30 * time.Second
const sampleRetention = 7 * 24 * time.Hour

type sampleRow struct {
	at     time.Time
	cpu    int64
	memory int64
}

func (s *Server) sampleLoop(ctx context.Context) {
	s.collect(ctx)
	ticker := time.NewTicker(sampleInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.collect(ctx)
		}
	}
}

func (s *Server) collect(ctx context.Context) {
	if s.Cluster == nil || s.DB == nil {
		return
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	live, err := s.Cluster.Read(cctx)
	if err != nil || !live.MetricsOK {
		return
	}
	cpu, memory := sumUsage(live.Namespaces)
	if err := s.recordSample(cctx, cpu, memory); err != nil {
		slog.Warn("console sample was not recorded")
	}
}

func sumUsage(namespaces []namespaceBody) (int64, int64) {
	var cpu, memory int64
	for _, ns := range namespaces {
		cpu += ns.CPUMillis
		memory += ns.MemoryBytes
	}
	return cpu, memory
}

func (s *Server) recordSample(ctx context.Context, cpu, memory int64) error {
	if s.DB == nil || s.DB.Pool == nil || cpu < 0 || memory < 0 {
		return errUnavailable
	}
	return s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM console_samples WHERE sampled_at < now() - ($1::bigint * interval '1 second')`, int64(sampleRetention/time.Second)); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO console_samples(sampled_at, cpu_millis, memory_bytes) VALUES (clock_timestamp(), $1, $2) ON CONFLICT DO NOTHING`, cpu, memory)
		return err
	})
}

func (s *Server) samplePoints(ctx context.Context, start time.Time, step time.Duration) ([]seriesPoint, error) {
	if s.DB == nil || s.DB.Pool == nil {
		return nil, errUnavailable
	}
	rows, err := s.DB.Pool.Query(ctx, `
		SELECT sampled_at, cpu_millis, memory_bytes
		FROM console_samples
		WHERE sampled_at >= $1
		ORDER BY sampled_at
		LIMIT 25000`, start)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var samples []sampleRow
	for rows.Next() {
		var item sampleRow
		if err := rows.Scan(&item.at, &item.cpu, &item.memory); err != nil {
			return nil, err
		}
		samples = append(samples, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return bucketSamples(samples, step), nil
}

func bucketSamples(samples []sampleRow, step time.Duration) []seriesPoint {
	if step <= 0 {
		step = time.Minute
	}
	type acc struct {
		at             time.Time
		cpu, memory, n int64
	}
	order := []int64{}
	buckets := map[int64]*acc{}
	for _, row := range samples {
		key := row.at.UTC().Truncate(step).Unix()
		bucket := buckets[key]
		if bucket == nil {
			bucket = &acc{at: time.Unix(key, 0).UTC()}
			buckets[key] = bucket
			order = append(order, key)
		}
		bucket.cpu += row.cpu
		bucket.memory += row.memory
		bucket.n++
	}
	out := make([]seriesPoint, 0, len(order))
	for _, key := range order {
		bucket := buckets[key]
		out = append(out, seriesPoint{At: bucket.at, CPU: bucket.cpu / bucket.n, Memory: bucket.memory / bucket.n})
	}
	return out
}
