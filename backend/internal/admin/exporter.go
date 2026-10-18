package admin

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

var exporterMetrics = map[string]bool{
	"cnpg_collector_up": true, "pg_up": true, "cnpg_pg_database_size_bytes": true,
	"cnpg_pg_wal_directory_size_bytes": true, "cnpg_pg_tablespace_size_bytes": true,
	"cnpg_pg_replication_lag": true, "cnpg_pg_stat_archiver_archived_count": true,
	"cnpg_pg_stat_archiver_failed_count": true, "cnpg_pg_stat_database_deadlocks": true,
	"cnpg_pg_stat_database_xact_commit": true, "cnpg_pg_stat_database_xact_rollback": true,
	"cnpg_pg_stat_bgwriter_buffers_backend": true,
}

func parseExporter(reader io.Reader, pod string, at time.Time) ([]Metric, error) {
	scanner := bufio.NewScanner(io.LimitReader(reader, (4<<20)+1))
	scanner.Buffer(make([]byte, 4096), 65536)
	out := []Metric{}
	total := 0
	for scanner.Scan() {
		line := scanner.Text()
		total += len(line) + 1
		if total > 4<<20 {
			return nil, errors.New("exporter response exceeds bound")
		}
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		nameAndValue := line
		name := ""
		if start := strings.IndexByte(line, '{'); start >= 0 {
			end := strings.LastIndexByte(line, '}')
			if end < start {
				continue
			}
			name = line[:start]
			nameAndValue = name + " " + line[end+1:]
		}
		fields := strings.Fields(nameAndValue)
		if len(fields) < 2 {
			continue
		}
		if name == "" {
			name = fields[0]
		}
		if !exporterMetrics[name] {
			continue
		}
		value, err := strconv.ParseFloat(fields[1], 64)
		if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
			continue
		}
		// Labels are not persisted. Aggregate matching samples per metric/pod below.
		found := false
		for i := range out {
			if out[i].Name == name {
				out[i].Value += value
				found = true
				break
			}
		}
		if !found {
			out = append(out, Metric{Name: name, Pod: pod, Value: value, SampledAt: at})
		}
		if len(out) > 100 {
			return nil, errors.New("exporter metric cardinality exceeds bound")
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, errors.New("invalid exporter response")
	}
	return out, nil
}
func collectExporters(ctx context.Context, targets []exporterTarget) (map[string]any, string, string, error) {
	if len(targets) == 0 {
		return nil, "unavailable", "No running CNPG exporter target was discovered", errors.New("no exporter targets")
	}
	if len(targets) > 20 {
		return nil, "unavailable", "Exporter target cardinality exceeds bound", errors.New("too many exporter targets")
	}
	metrics := []Metric{}
	success := 0
	for _, target := range targets {
		ip := net.ParseIP(target.ip)
		if ip == nil || ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() {
			continue
		}
		// The target address comes exclusively from a just-observed CNPG pod. Dial
		// ignores proxy variables and cannot resolve or follow arbitrary URLs.
		address := net.JoinHostPort(ip.String(), "9187")
		transport := &http.Transport{Proxy: nil, DialContext: func(ctx context.Context, network, requested string) (net.Conn, error) {
			if network != "tcp" || requested != address {
				return nil, errors.New("exporter destination refused")
			}
			return (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "tcp", address)
		}, ResponseHeaderTimeout: 2 * time.Second, MaxResponseHeaderBytes: 65536, DisableKeepAlives: true}
		client := &http.Client{Transport: transport, Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("exporter redirects are refused") }}
		req, err := http.NewRequestWithContext(ctx, "GET", "http://"+address+"/metrics", nil)
		if err != nil {
			continue
		}
		response, err := client.Do(req)
		if err != nil {
			continue
		}
		if response.StatusCode != 200 {
			response.Body.Close()
			continue
		}
		samples, err := parseExporter(response.Body, target.pod, time.Now().UTC())
		response.Body.Close()
		transport.CloseIdleConnections()
		if err != nil || len(samples) == 0 {
			continue
		}
		success++
		metrics = append(metrics, samples...)
	}
	if success == 0 {
		return nil, "unavailable", "CNPG exporter metrics are unavailable", fmt.Errorf("all %d exporter scrapes failed", len(targets))
	}
	storage := map[string]any{"filesystem": map[string]string{"status": "unsupported", "reason": "No allowlisted local filesystem usage metric is configured"}}
	for key, metricName := range map[string]string{"logicalDatabase": "cnpg_pg_database_size_bytes", "walDirectory": "cnpg_pg_wal_directory_size_bytes", "tablespaces": "cnpg_pg_tablespace_size_bytes"} {
		found := false
		for _, metric := range metrics {
			if metric.Name == metricName {
				found = true
				break
			}
		}
		status, reason := "unsupported", "The exporter did not advertise the allowlisted metric"
		if found {
			status, reason = "ok", ""
		}
		storage[key] = map[string]string{"status": status, "reason": reason}
	}
	data := map[string]any{"metrics": metrics, "targets": len(targets), "successfulTargets": success, "storage": storage}
	if success < len(targets) {
		return data, "partial", "Some CNPG exporter targets could not be observed", nil
	}
	return data, "ok", "", nil
}
