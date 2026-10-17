package admin

import (
	"context"
	"net/http"
	"sync"
	"time"
)

const (
	coverOK          = "ok"
	coverPartial     = "partial"
	coverUnavailable = "unavailable"
	sourceMonitoring = "monitoring"
	sourceSamples    = "samples"
)

type clusterBody struct {
	SampledAt  string          `json:"sampledAt"`
	Coverage   coverageBody    `json:"coverage"`
	Totals     totalsBody      `json:"totals"`
	Disk       diskEnvelope    `json:"disk"`
	Namespaces []namespaceBody `json:"namespaces"`
}

type coverageBody struct {
	Metrics    string `json:"metrics"`
	Monitoring string `json:"monitoring"`
	Tip        string `json:"tip"`
}

type totalsBody struct {
	CPUMillis          int64 `json:"cpuMillis"`
	MemoryBytes        int64 `json:"memoryBytes"`
	CPURequestMillis   int64 `json:"cpuRequestMillis"`
	MemoryRequestBytes int64 `json:"memoryRequestBytes"`
}

type diskEnvelope struct {
	Postgres diskBody `json:"postgres"`
}

type diskBody struct {
	LogicalBytes     int64  `json:"logicalBytes"`
	PVCCapacityBytes *int64 `json:"pvcCapacityBytes"`
	VolumeUsedBytes  *int64 `json:"volumeUsedBytes"`
	Coverage         string `json:"coverage"`
}

type namespaceBody struct {
	Name        string           `json:"name"`
	CPUMillis   int64            `json:"cpuMillis"`
	MemoryBytes int64            `json:"memoryBytes"`
	Deployments []deploymentBody `json:"deployments"`
}

type deploymentBody struct {
	Name               string    `json:"name"`
	Replicas           int64     `json:"replicas"`
	Ready              int64     `json:"ready"`
	CPUMillis          int64     `json:"cpuMillis"`
	MemoryBytes        int64     `json:"memoryBytes"`
	CPURequestMillis   int64     `json:"cpuRequestMillis"`
	MemoryRequestBytes int64     `json:"memoryRequestBytes"`
	Pods               []podBody `json:"pods"`
}

type podBody struct {
	Name               string `json:"name"`
	CPUMillis          int64  `json:"cpuMillis"`
	MemoryBytes        int64  `json:"memoryBytes"`
	CPURequestMillis   int64  `json:"cpuRequestMillis"`
	MemoryRequestBytes int64  `json:"memoryRequestBytes"`
	Ready              bool   `json:"ready"`
}

type seriesBody struct {
	Range  string      `json:"range"`
	Source string      `json:"source"`
	Points []pointBody `json:"points"`
}

type pointBody struct {
	T             string `json:"t"`
	CPUMillis     int64  `json:"cpuMillis"`
	MemoryBytes   int64  `json:"memoryBytes"`
	DiskUsedBytes *int64 `json:"diskUsedBytes"`
}

type seriesPoint struct {
	At     time.Time
	CPU    int64
	Memory int64
	Disk   *int64
}

type workloadSource interface {
	Read(context.Context) (liveSet, error)
}

type metricSource interface {
	Series(ctx context.Context, start, end time.Time, step time.Duration) ([]seriesPoint, error)
	VolumeUsed(context.Context) (*int64, error)
}

type liveSet struct {
	MetricsOK  bool
	Namespaces []namespaceBody
	PVCBytes   *int64
}

func (s *Server) cluster(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	var (
		live           liveSet
		liveErr        error
		volume         *int64
		monitorErr     error
		logical        int64
		logicalOK      bool
		tipOK          bool
		monitorMissing = s.Monitor == nil
	)
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		if s.Cluster == nil {
			liveErr = errUnavailable
			return
		}
		live, liveErr = s.Cluster.Read(ctx)
	}()
	go func() {
		defer wg.Done()
		if s.Monitor == nil {
			monitorErr = errUnavailable
			return
		}
		volume, monitorErr = s.Monitor.VolumeUsed(ctx)
	}()
	go func() {
		defer wg.Done()
		logical, logicalOK = s.logicalSize(ctx)
		_, tipOK = s.tip(ctx)
	}()
	wg.Wait()

	coverage := coverageBody{Metrics: coverUnavailable, Monitoring: coverUnavailable, Tip: coverUnavailable}
	namespaces := []namespaceBody{}
	var capacity *int64
	if liveErr == nil {
		namespaces = live.Namespaces
		if namespaces == nil {
			namespaces = []namespaceBody{}
		}
		capacity = live.PVCBytes
		if live.MetricsOK {
			coverage.Metrics = coverOK
		} else {
			zeroUsage(namespaces)
		}
	}
	if !monitorMissing && monitorErr == nil {
		coverage.Monitoring = coverOK
	}
	if tipOK {
		coverage.Tip = coverOK
	}
	if !logicalOK {
		logical = 0
	}
	respond(w, http.StatusOK, clusterBody{
		SampledAt:  s.now().UTC().Format(time.RFC3339),
		Coverage:   coverage,
		Totals:     totalsOf(namespaces),
		Disk:       diskEnvelope{Postgres: diskBody{LogicalBytes: logical, PVCCapacityBytes: capacity, VolumeUsedBytes: volume, Coverage: diskCoverage(logicalOK, volume, capacity)}},
		Namespaces: namespaces,
	})
}

func zeroUsage(namespaces []namespaceBody) {
	for i := range namespaces {
		namespaces[i].CPUMillis = 0
		namespaces[i].MemoryBytes = 0
		for j := range namespaces[i].Deployments {
			namespaces[i].Deployments[j].CPUMillis = 0
			namespaces[i].Deployments[j].MemoryBytes = 0
			for k := range namespaces[i].Deployments[j].Pods {
				namespaces[i].Deployments[j].Pods[k].CPUMillis = 0
				namespaces[i].Deployments[j].Pods[k].MemoryBytes = 0
			}
		}
	}
}

func totalsOf(namespaces []namespaceBody) totalsBody {
	var totals totalsBody
	for _, ns := range namespaces {
		totals.CPUMillis += ns.CPUMillis
		totals.MemoryBytes += ns.MemoryBytes
		for _, deploy := range ns.Deployments {
			totals.CPURequestMillis += deploy.CPURequestMillis
			totals.MemoryRequestBytes += deploy.MemoryRequestBytes
		}
	}
	return totals
}

func diskCoverage(logicalOK bool, volume, capacity *int64) string {
	known := 0
	if logicalOK {
		known++
	}
	if volume != nil {
		known++
	}
	if capacity != nil {
		known++
	}
	if known == 0 {
		return coverUnavailable
	}
	if logicalOK && volume != nil && capacity != nil {
		return coverOK
	}
	return coverPartial
}

func (s *Server) logicalSize(ctx context.Context) (int64, bool) {
	if s.DB == nil || s.DB.Pool == nil {
		return 0, false
	}
	var size int64
	if err := s.DB.Pool.QueryRow(ctx, `SELECT pg_database_size(current_database())`).Scan(&size); err != nil || size < 0 {
		return 0, false
	}
	return size, true
}

func (s *Server) series(w http.ResponseWriter, r *http.Request) {
	label := r.URL.Query().Get("range")
	window, step, ok := seriesWindow(label)
	if !ok {
		respond(w, http.StatusBadRequest, messageBody{Error: "Invalid range."})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	end := s.now().UTC()
	start := end.Add(-window)
	if s.Monitor != nil {
		points, err := s.Monitor.Series(ctx, start, end, step)
		if err == nil && len(points) > 0 {
			respond(w, http.StatusOK, seriesBody{Range: label, Source: sourceMonitoring, Points: encodePoints(points)})
			return
		}
	}
	points, err := s.samplePoints(ctx, start, step)
	if err == nil && len(points) > 0 {
		respond(w, http.StatusOK, seriesBody{Range: label, Source: sourceSamples, Points: encodePoints(points)})
		return
	}
	respond(w, http.StatusOK, seriesBody{Range: label, Source: coverUnavailable, Points: []pointBody{}})
}

func seriesWindow(label string) (time.Duration, time.Duration, bool) {
	switch label {
	case "1h":
		return time.Hour, time.Minute, true
	case "24h":
		return 24 * time.Hour, 5 * time.Minute, true
	case "7d":
		return 7 * 24 * time.Hour, time.Hour, true
	default:
		return 0, 0, false
	}
}

func encodePoints(points []seriesPoint) []pointBody {
	out := make([]pointBody, 0, len(points))
	for _, point := range points {
		out = append(out, pointBody{T: point.At.UTC().Format(time.RFC3339), CPUMillis: point.CPU, MemoryBytes: point.Memory, DiskUsedBytes: point.Disk})
	}
	return out
}
