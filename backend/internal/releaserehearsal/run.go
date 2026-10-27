// Package releaserehearsal controls one fixed, disposable, network-isolated
// actual-image fixture. It neither configures nor qualifies a cloud runtime.
package releaserehearsal

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/benelferink/nft-market/backend/internal/admin"
	"github.com/benelferink/nft-market/backend/internal/rehearsal"
)

const (
	bootstrapURL          = "postgresql://aggro_rehearsal_admin@127.0.0.1:5432/postgres?sslmode=disable"
	controlAddress        = "127.0.0.1:18089"
	providerAddress       = "127.0.0.1:18337"
	apiAddress            = "127.0.0.1:18080"
	consoleAddress        = "127.0.0.1:18081"
	fixturePassword       = "nft321-local-synthetic-console-password-only"
	fixtureSlot     int64 = 100000000
	maxResponse           = 128 << 10
	maxReceipt            = 16 << 10
	serveLimit            = 420 * time.Second
)

type Check struct {
	Name   string `json:"name"`
	Passed bool   `json:"passed"`
}

type Facts struct {
	MigrationIdentities        int        `json:"migrationIdentities"`
	PreservedRows              int        `json:"preservedRows"`
	CohortSHA256               string     `json:"cohortSha256,omitempty"`
	CheckpointHeight           int64      `json:"checkpointHeight"`
	CheckpointSlot             int64      `json:"checkpointSlot"`
	CheckpointHash             string     `json:"checkpointHash,omitempty"`
	WatchHash                  string     `json:"watchHash,omitempty"`
	MintQuantity               string     `json:"mintQuantity,omitempty"`
	MintRows                   int        `json:"mintRows"`
	TransactionRows            int        `json:"transactionRows"`
	APIListingStatus           int        `json:"apiListingStatus"`
	APIListingItems            int        `json:"apiListingItems"`
	APIListingShapeKnown       bool       `json:"apiListingShapeKnown"`
	SourceOwnerSHA256          string     `json:"sourceOwnerSha256,omitempty"`
	SourceFenceSHA256          string     `json:"sourceFenceSha256,omitempty"`
	SourceLeaseUntil           *time.Time `json:"sourceLeaseUntil"`
	WorkerReady                bool       `json:"workerReady"`
	WorkerObservedAt           *time.Time `json:"workerObservedAt"`
	RecoveryEpisodeID          string     `json:"recoveryEpisodeId,omitempty"`
	RecoveryState              string     `json:"recoveryState,omitempty"`
	RecoveryAttempts           string     `json:"recoveryAttempts,omitempty"`
	RecoveryFailures           int        `json:"recoveryFailures"`
	RecoveryReady              int        `json:"recoveryReady"`
	RecoveryRetryAt            *time.Time `json:"recoveryRetryAt"`
	RecoveryRetryDue           bool       `json:"recoveryRetryDue"`
	ActiveSessions             int64      `json:"activeSessions"`
	PeakSessions               int64      `json:"peakSessions"`
	InjectedUpgradeFailures    int64      `json:"injectedUpgradeFailures"`
	SyntheticInitialGate       bool       `json:"syntheticInitialGate"`
	SyntheticOverlapRejections int64      `json:"syntheticOverlapRejections"`
	CollectorSampledAt         *time.Time `json:"collectorSampledAt"`
	CollectorCheckedAt         *time.Time `json:"collectorCheckedAt"`
	ObserverLeaseLive          bool       `json:"observerLeaseLive"`
	DisconnectedTargets        int        `json:"disconnectedTargets"`
	DisconnectionProved        bool       `json:"disconnectionProved"`
}

type Receipt struct {
	SchemaVersion            int       `json:"schemaVersion"`
	Kind                     string    `json:"kind"`
	Phase                    string    `json:"phase"`
	Passed                   bool      `json:"passed"`
	Code                     string    `json:"code"`
	LocalOnly                bool      `json:"localOnly"`
	RuntimeMode              string    `json:"runtimeMode"`
	CheckedAt                time.Time `json:"checkedAt"`
	Checks                   []Check   `json:"checks"`
	Facts                    Facts     `json:"facts"`
	NativeQualified          bool      `json:"nativeQualified"`
	PhysicalClosureQualified bool      `json:"physicalClosureQualified"`
	BillingKnown             bool      `json:"billingKnown"`
	CutoverAuthorized        bool      `json:"cutoverAuthorized"`
}

func receipt(phase, code string) Receipt {
	return Receipt{SchemaVersion: 1, Kind: "LocalActualImageRuntimeCheck", Phase: phase, Code: code,
		LocalOnly: true, RuntimeMode: "legacy-loopback", CheckedAt: time.Now().UTC(), Checks: []Check{}}
}

func phaseAllowed(phase string) bool {
	switch phase {
	case "ready", "initial", "crashed", "failed", "restarted", "sql-disconnected", "final":
		return true
	}
	return false
}

// Run deliberately accepts no paths, credentials, URLs, SQL or option flags.
// Every failure label is fixed; invalid arguments and remote bodies are not echoed.
func Run(ctx context.Context, args []string, output io.Writer) int {
	if len(args) == 0 {
		return emit(output, receipt("command", "invalid-command"))
	}
	switch args[0] {
	case "config":
		if len(args) != 1 {
			return emit(output, receipt("command", "invalid-command"))
		}
		hash, err := admin.HashPassword(fixturePassword)
		if err != nil {
			return emit(output, receipt("config", "configuration-unavailable"))
		}
		// This one synthetic secret-bearing result is for runner memory only.
		if json.NewEncoder(output).Encode(struct {
			PasswordHash string `json:"consolePasswordHash"`
		}{hash}) != nil {
			return 1
		}
		return 0
	case "bootstrap":
		if len(args) != 1 {
			return emit(output, receipt("command", "invalid-command"))
		}
		bounded, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		out := receipt("bootstrap", "bootstrap-unavailable")
		if rehearsal.Bootstrap(bounded, bootstrapURL) == nil {
			out.Passed = true
			out.Code = "none"
		}
		return emit(output, out)
	case "serve":
		if len(args) != 1 {
			return emit(output, receipt("command", "invalid-command"))
		}
		if serve(ctx, output) != nil {
			return emit(output, receipt("serve", "fixture-unavailable"))
		}
		return 0
	case "check":
		if len(args) != 2 || !phaseAllowed(args[1]) {
			return emit(output, receipt("command", "invalid-command"))
		}
		return remote(ctx, output, http.MethodGet, "/check/"+args[1], args[1])
	case "disconnect-sql":
		if len(args) != 1 {
			return emit(output, receipt("command", "invalid-command"))
		}
		return remote(ctx, output, http.MethodPost, "/disconnect-sql", "disconnect-sql")
	}
	return emit(output, receipt("command", "invalid-command"))
}

func emit(output io.Writer, out Receipt) int {
	if json.NewEncoder(output).Encode(out) != nil || !out.Passed {
		return 1
	}
	return 0
}

func localClient() *http.Client {
	dialer := &net.Dialer{Timeout: time.Second, KeepAlive: 5 * time.Second}
	return &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{Proxy: nil, MaxConnsPerHost: 2, MaxIdleConnsPerHost: 1, IdleConnTimeout: 5 * time.Second,
			DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
				if network != "tcp" || (address != controlAddress && address != apiAddress && address != consoleAddress) {
					return nil, errors.New("fixed loopback route required")
				}
				return dialer.DialContext(ctx, network, address)
			}}}
}

func remote(ctx context.Context, output io.Writer, method, path, phase string) int {
	client := localClient()
	defer client.CloseIdleConnections()
	return remoteUsingClient(ctx, output, method, path, phase, client)
}

func remoteUsingClient(ctx context.Context, output io.Writer, method, path, phase string, client *http.Client) int {
	limit := phaseLimit(phase)
	bounded, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	// A lost response must never replay the one connection-loss operation.
	if method == http.MethodPost {
		return emit(output, readControl(bounded, client, method, path, phase))
	}
	for {
		out := readControl(bounded, client, method, path, phase)
		if out.Passed {
			return emit(output, out)
		}
		if phase == "sql-disconnected" {
			emit(output, out)
			if out.Code == "not-ready" || out.Code == "observation-unavailable" || out.Code == "control-unavailable" {
				return 2
			}
			return 1
		}
		if out.Code != "not-ready" && out.Code != "observation-unavailable" && out.Code != "control-unavailable" {
			return emit(output, out)
		}
		timer := time.NewTimer(time.Second)
		select {
		case <-bounded.Done():
			timer.Stop()
			return emit(output, out)
		case <-timer.C:
		}
	}
}

func phaseLimit(phase string) time.Duration {
	switch phase {
	case "ready", "final":
		return 40 * time.Second
	case "initial":
		return 85 * time.Second
	case "crashed":
		return 15 * time.Second
	case "failed":
		return 145 * time.Second
	case "restarted":
		return 215 * time.Second
	case "sql-disconnected":
		return 3 * time.Second
	case "disconnect-sql":
		return 12 * time.Second
	}
	return time.Second
}

func readControl(ctx context.Context, client *http.Client, method, path, phase string) Receipt {
	out := receipt(phase, "control-unavailable")
	req, err := http.NewRequestWithContext(ctx, method, "http://"+controlAddress+path, nil)
	if err != nil {
		return out
	}
	response, err := client.Do(req)
	if err != nil {
		return out
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, maxReceipt+1))
	if err != nil || len(body) > maxReceipt || response.StatusCode != http.StatusOK {
		return out
	}
	decoder := json.NewDecoder(strings.NewReader(string(body)))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&out) != nil || decoder.Decode(new(any)) != io.EOF || !validReceipt(out, phase) {
		return receipt(phase, "invalid-control-receipt")
	}
	return out
}

func validReceipt(out Receipt, phase string) bool {
	if out.SchemaVersion != 1 || out.Kind != "LocalActualImageRuntimeCheck" || out.Phase != phase || !out.LocalOnly || out.RuntimeMode != "legacy-loopback" || out.NativeQualified || out.PhysicalClosureQualified || out.BillingKnown || out.CutoverAuthorized || len(out.Checks) > 32 {
		return false
	}
	switch out.Code {
	case "none", "not-ready", "control-unavailable", "observation-unavailable", "invalid-phase", "failure-injection-unavailable", "connection-loss-refused":
	default:
		return false
	}
	all := len(out.Checks) > 0
	for _, check := range out.Checks {
		all = all && check.Passed
		if len(check.Name) == 0 || len(check.Name) > 80 {
			return false
		}
		for _, r := range check.Name {
			if !(r >= 'a' && r <= 'z' || r == '-') {
				return false
			}
		}
	}
	if out.Passed != all || (out.Passed && out.Code != "none") || (!out.Passed && out.Code == "none") {
		return false
	}
	for _, hash := range []string{out.Facts.CohortSHA256, out.Facts.CheckpointHash, out.Facts.WatchHash, out.Facts.SourceOwnerSHA256, out.Facts.SourceFenceSHA256} {
		if hash != "" && !hex64(hash) {
			return false
		}
	}
	for _, decimal := range []string{out.Facts.MintQuantity, out.Facts.RecoveryEpisodeID, out.Facts.RecoveryAttempts} {
		if len(decimal) > 24 {
			return false
		}
		for _, r := range decimal {
			if r < '0' || r > '9' {
				return false
			}
		}
	}
	switch out.Facts.RecoveryState {
	case "", "retrying", "connecting", "escalated", "resolved":
	default:
		return false
	}
	return true
}

func hex64(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, r := range value {
		if !(r >= 'a' && r <= 'f' || r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}
