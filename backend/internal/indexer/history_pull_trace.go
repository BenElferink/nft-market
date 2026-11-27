package indexer

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/benelferink/nft-market/backend/internal/provider"
)

// historyPullTrace records where one discovery pull spends its time. It only
// measures existing boundaries; it never changes pull, proof or commit order.
type historyPullTrace struct {
	source  string
	started time.Time
	open    time.Duration // checkpoint proof plus process/session setup
	// sessionWait is the part of open spent waiting for the shared native
	// provider session slot; a stuck slot shows here at once.
	sessionWait time.Duration
	stream      time.Duration // buffering blocks until the source is closed
	stability   time.Duration // independent node stability proof
	decode      time.Duration // original block decoding before the SQL fence
	commit      time.Duration // fenced SQL commit
	ack         time.Duration // cursor re-read plus native acknowledgement

	mediaQueries int // latest-mint media statements run by the commit
	// checkpointProof is "proved" or "reused" for a native pull; empty otherwise.
	checkpointProof string
	// streamSQL is the admission SQL time inside stream (two statements per
	// frame); the rest of stream is the provider exchange.
	streamSQL time.Duration
	// prefetch is how this pull treated a parked successor prefetch: "used" or
	// "discarded:<reason>"; empty when none was parked. prefetchNext is whether
	// this pull started one for its successor ("started" or "skipped:<reason>").
	prefetch     string
	prefetchNext string
	prefetchWait time.Duration
	// prefetchError is the fixed error class of a discarded:error prefetch.
	prefetchError string
}

func newHistoryPullTrace(source string) *historyPullTrace {
	return &historyPullTrace{source: source, started: time.Now()}
}

// historyStopReason maps the pull loop's stop marker, or its error, onto the
// stable vocabulary used in logs and the worker snapshot.
func historyStopReason(stop string, err error) string {
	if err != nil {
		if errors.Is(err, provider.ErrChainSourceYield) {
			return "yield"
		}
		return "error"
	}
	switch stop {
	case "mint-units":
		return "unit_bound"
	case "bytes":
		return "byte_bound"
	case "blocks":
		return "block_bound"
	case "responses":
		return "response_bound"
	case "deadline":
		return "stream_budget"
	case "stable-tip":
		return "tip"
	case "provider-yield":
		return "provider_yield"
	case "target":
		return "target"
	}
	return "bound"
}

// historyErrorClass is a fixed vocabulary: raw error text may carry endpoints.
func historyErrorClass(err error) string {
	switch {
	case err == nil, errors.Is(err, provider.ErrChainSourceYield):
		return ""
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return "context"
	case errors.Is(err, errHistoryRollback):
		return "rollback"
	case errors.Is(err, provider.ErrChainCheckpointContradiction), errors.Is(err, provider.ErrChainSourceEvidence), errors.Is(err, provider.ErrChainCandidateChanged):
		return "evidence"
	case errors.Is(err, provider.ErrChainSourceUnavailable):
		return "unavailable"
	case errors.Is(err, provider.ErrChainSourceThrottled):
		return "throttled"
	case errors.Is(err, provider.ErrAdmissionLeaseLost):
		return "lease_lost"
	case errors.Is(err, provider.ErrAdmissionUnavailable):
		return "admission_unavailable"
	}
	var capacity provider.AdmissionError
	if errors.As(err, &capacity) {
		return "admission"
	}
	return "other"
}

func countMintedUnits(blocks []Block) int {
	units := map[string]bool{}
	for _, b := range blocks {
		m, err := MintUnits(b)
		if err != nil {
			continue
		}
		for unit := range m {
			units[unit] = true
		}
	}
	return len(units)
}

// recordHistoryPull emits one structured line per pull and caches its summary
// for the worker snapshot. from is the durable cursor the pull started at.
func (e *Engine) recordHistoryPull(tr *historyPullTrace, fromHeight, fromSlot int64, pull historyPull, err error) {
	toHeight, toSlot := fromHeight, fromSlot
	if n := len(pull.blocks); n > 0 {
		toHeight, toSlot = pull.blocks[n-1].Height, pull.blocks[n-1].Slot
	}
	ms := func(d time.Duration) int64 { return d.Milliseconds() }
	total := time.Since(tr.started)
	reason := historyStopReason(pull.stop, err)
	attrs := []any{"source", tr.source, "stop_reason", reason, "blocks", len(pull.blocks), "bytes", pull.bytes, "minted_units", countMintedUnits(pull.blocks),
		"from_height", fromHeight, "from_slot", fromSlot, "to_height", toHeight, "to_slot", toSlot,
		"open_ms", ms(tr.open), "session_wait_ms", ms(tr.sessionWait), "stream_ms", ms(tr.stream), "stability_ms", ms(tr.stability), "decode_ms", ms(tr.decode), "commit_ms", ms(tr.commit), "ack_ms", ms(tr.ack), "total_ms", ms(total), "media_queries", tr.mediaQueries}
	if tr.checkpointProof != "" && tr.source == "native" {
		attrs = append(attrs, "checkpoint_proof", tr.checkpointProof)
	}
	if tr.source == "native" {
		attrs = append(attrs, "stream_sql_ms", ms(tr.streamSQL))
		if tr.prefetch != "" {
			attrs = append(attrs, "prefetch", tr.prefetch, "prefetch_wait_ms", ms(tr.prefetchWait))
			if tr.prefetchError != "" {
				attrs = append(attrs, "prefetch_error", tr.prefetchError)
			}
		}
		if tr.prefetchNext != "" {
			attrs = append(attrs, "prefetch_next", tr.prefetchNext)
		}
	}
	if class := historyErrorClass(err); class != "" {
		attrs = append(attrs, "error_class", class)
		// Fixed step name of a failed native open; never provider text.
		if phase := provider.OpenPhase(err); phase != "" {
			attrs = append(attrs, "error_phase", phase)
		}
	}
	// An idle pull at the tip yields every cycle; keep it out of INFO and out
	// of lastPull so the snapshot shows the last pull that did real work.
	if reason == "yield" {
		slog.Debug("history pull", attrs...)
		return
	}
	slog.Info("history pull", attrs...)
	e.WorkerStatus.observePull(WorkerLastPull{StopReason: reason, Blocks: len(pull.blocks), TotalMs: ms(total), FinishedAt: time.Now().UTC()})
}
