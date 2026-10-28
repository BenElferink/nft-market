package rehearsal

// Everything in this file is a disposable fixture. The only peer is an exact
// literal-loopback listener whose origin is frozen in the transferred job. No
// production provider, signature, ledger or physical-termination proof is used.
import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const recoveryJob = "00000000-0000-4000-8000-000000000313"
const recoveryQueue = "local-provider-deferred"
const recoveryMagic = 764824073

var recoveryInvariantQueries = map[string]string{
	"providerRecovery":    `SELECT jsonb_build_array('port',to_jsonb(p))::text FROM provider_admission_ports p UNION ALL SELECT jsonb_build_array('episode',to_jsonb(e))::text FROM provider_session_recovery_episodes e UNION ALL SELECT jsonb_build_array('attempt',to_jsonb(a))::text FROM provider_session_recovery_attempts a UNION ALL SELECT jsonb_build_array('waiter',to_jsonb(w))::text FROM provider_admission_waiters w ORDER BY 1`,
	"providerDeferredJob": `SELECT to_jsonb(j)::text FROM indexer_jobs j WHERE id='` + recoveryJob + `' ORDER BY 1`,
}

type RecoveryContinuation struct {
	Kind                    string    `json:"kind"`
	Before                  Snapshot  `json:"beforeContinuation"`
	After                   Snapshot  `json:"afterContinuation"`
	EpisodeID               int64     `json:"episodeId"`
	PortID                  string    `json:"opaquePortId"`
	PredecessorToken        int64     `json:"predecessorToken"`
	PriorCandidateToken     int64     `json:"priorCandidateToken"`
	SuccessorToken          int64     `json:"successorToken"`
	PriorAttempts           int64     `json:"priorAttempts"`
	SuccessorAttempts       int64     `json:"successorAttempts"`
	PersistedRetryAt        time.Time `json:"persistedRetryAt"`
	PersistedCooldownUntil  time.Time `json:"persistedCooldownUntil"`
	PersistedLeaseExpiresAt time.Time `json:"persistedLeaseExpiresAt"`
	PersistedJobRunAt       time.Time `json:"persistedJobRunAt"`
	PriorJobToken           int64     `json:"priorJobToken"`
	SuccessorJobToken       int64     `json:"successorJobToken"`
	JobDataErrorAttempts    int       `json:"jobDataErrorAttempts"`
	WaitedMilliseconds      int64     `json:"waitedForNativeDeadlinesMs"`
	PeerConnections         int32     `json:"localPeerConnections"`
	NetworkProofCalls       int32     `json:"sameSocketNetworkProofCalls"`
	SubmissionDispatches    int32     `json:"syntheticSubmissionDispatches"`
	SubmissionAcknowledged  bool      `json:"syntheticSubmissionAcknowledged"`
	SubmissionRetrySafe     bool      `json:"syntheticSubmissionRetrySafe"`
	SignedCBORSHA256        string    `json:"syntheticSignedCborSha256"`
	StaleOutcomeRejected    bool      `json:"staleOutcomeRejected"`
	StaleClaimRejected      bool      `json:"staleClaimRejected"`
	PhysicalClosureProved   bool      `json:"remotePhysicalClosureProved"`
	ProviderBillingKnown    bool      `json:"providerBillingKnown"`
	SQLBackendPID           uint32    `json:"sqlBackendPid"`
}

func recoveryPort(origin string) (store.AdmissionPort, error) {
	host, port, err := net.SplitHostPort(origin)
	n, conversion := strconv.Atoi(port)
	if err != nil || host != "127.0.0.1" || conversion != nil || n < 1024 || n > 65535 || n == 55690 || origin != net.JoinHostPort(host, strconv.Itoa(n)) {
		return store.AdmissionPort{}, errors.New("exact literal-loopback fixture origin required")
	}
	sum := sha256.Sum256([]byte("ogmios|" + origin))
	return store.AdmissionPort{Network: "mainnet", Provider: "ogmios", ID: hex.EncodeToString(sum[:])}, nil
}

func seedProviderRecovery(ctx context.Context, p *pgxpool.Pool) error {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	origin := listener.Addr().String()
	if err = listener.Close(); err != nil {
		return err
	}
	port, err := recoveryPort(origin)
	if err != nil {
		return err
	}
	err = pgx.BeginFunc(ctx, p, func(tx pgx.Tx) error {
		// Retry/cooldown/quarantine for the continued port are already naturally
		// due. The separate escalated episode retains a real future five-minute
		// deadline; no restore or continuation updates any existing deadline.
		for _, f := range []struct {
			id, predecessor, candidate, state string
			base, attempts                    int64
		}{
			{port.ID, strings.Repeat("1", 32), strings.Repeat("2", 32), "retrying", 40, 3},
			{strings.Repeat("e", 64), strings.Repeat("5", 32), strings.Repeat("6", 32), "escalated", 70, 8},
			{strings.Repeat("f", 64), strings.Repeat("7", 32), strings.Repeat("8", 32), "resolved", 90, 3},
		} {
			owner := f.candidate
			if f.state == "resolved" {
				owner = ""
			}
			if _, err := tx.Exec(ctx, `INSERT INTO provider_admission_ports(network,provider,port_id,lease_owner,lease_token,lease_class,last_class,usable_until,expires_at,cooldown_until,sessions_admitted,protocol_calls,protocol_messages) VALUES('mainnet','ogmios',$1,$2,$3,0,0,CASE WHEN $4='resolved' THEN now()-interval '500 milliseconds' ELSE now()-interval '7 seconds' END,CASE WHEN $4='resolved' THEN now()+interval '1500 milliseconds' ELSE now()-interval '5 seconds' END,CASE WHEN $4='escalated' THEN now()+interval '29 seconds' ELSE now()-interval '20 seconds' END,$3,17,29)`, f.id, owner, f.base+f.attempts, f.state); err != nil {
				return err
			}
			var id int64
			if err := tx.QueryRow(ctx, `INSERT INTO provider_session_recovery_episodes(network,provider,port_id,predecessor_owner,predecessor_token,state,attempts,candidate_owner,candidate_token,created_at,updated_at,next_retry_at,escalated_at,resolved_at) VALUES('mainnet','ogmios',$1,$2,$3,$4,$5,$6,$7,now()-interval '1 day',now()-interval '1 second',CASE WHEN $4='escalated' THEN now()+interval '299 seconds' WHEN $4='resolved' THEN now()-interval '1 hour'+interval '243 seconds' ELSE now()-interval '1 second' END,CASE WHEN $4='escalated' THEN now()-interval '1 second' END,CASE WHEN $4='resolved' THEN now()-interval '1 second' END) RETURNING id`, f.id, f.predecessor, f.base, f.state, f.attempts, f.candidate, f.base+f.attempts).Scan(&id); err != nil {
				return err
			}
			for i := int64(1); i <= f.attempts; i++ {
				attemptOwner := fmt.Sprintf("%032x", f.base+i)
				outcomes := []string{"transport"}
				if i == f.attempts {
					attemptOwner = f.candidate
					switch f.state {
					case "retrying":
						outcomes = []string{"transport", "close_failed"}
					case "escalated":
						outcomes = []string{"throttled", "transport"}
					case "resolved":
						outcomes = []string{"ready"}
					}
				}
				finishedAgo := 5
				startedAgo := 10
				if f.state != "retrying" {
					finishedAgo = 1
				}
				if f.state == "resolved" {
					startedAgo = 5
				}
				// Earlier attempts have 120-second spacing, exceeding every prior
				// transport delay (1..64 seconds). The final ready starts after the
				// retained prior retry and its port closes only after ready.
				if _, err := tx.Exec(ctx, `INSERT INTO provider_session_recovery_attempts(episode_id,token,owner,started_at,finished_at,outcomes) VALUES($1,$2,$3,CASE WHEN $7 THEN now()-make_interval(secs=>$8) ELSE now()-interval '1 hour'+make_interval(secs=>$4) END,CASE WHEN $7 THEN now()-make_interval(secs=>$5) ELSE now()-interval '1 hour'+make_interval(secs=>$4)+interval '1 second' END,$6)`, id, f.base+i, attemptOwner, float64(i*120), float64(finishedAgo), outcomes, i == f.attempts, float64(startedAgo)); err != nil {
					return err
				}
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO provider_admission_ports(network,provider,port_id,lease_owner,lease_token,sessions_admitted,usable_until,expires_at) VALUES('mainnet','utxorpc',repeat('c',64),repeat('9',32),12,12,now()-interval '5 seconds',now()-interval '2 seconds')`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO provider_admission_waiters(network,provider,port_id,owner,work_class,expires_at) SELECT 'mainnet','ogmios',port_id,repeat('4',32),4,now()-interval '1 second' FROM provider_admission_ports WHERE port_id=$1`, port.ID); err != nil {
			return err
		}
		// Deliberate real nextval gaps represent aborted/removed historic rows.
		// The full capture includes last_value/is_called, not just max(id).
		_, err := tx.Exec(ctx, `SELECT nextval(pg_get_serial_sequence('provider_session_recovery_episodes','id')); SELECT nextval(pg_get_serial_sequence('provider_admission_waiters','sequence'))`)
		return err
	})
	if err != nil {
		return err
	}
	payload := store.Document{"kind": "local-provider-recovery", "windowId": "local-window", "providerOrigin": origin, "signedIntentBodyHash": strings.Repeat("d", 64)}
	if _, err = p.Exec(ctx, `INSERT INTO indexer_jobs(id,queue,payload,idempotency_key,claim_token,locked_until,attempts,max_attempts,run_at) VALUES($1,$2,$3,'local-provider-deferred-313',80,clock_timestamp()+interval '60 seconds',4,8,clock_timestamp())`, recoveryJob, recoveryQueue, store.JSON(payload)); err != nil {
		return err
	}
	return (queue.Queue{DB: &store.DB{Pool: p}}).DeferProvider(ctx, &queue.Job{ID: recoveryJob, Queue: recoveryQueue, Token: 80}, time.Second)
}

func checkProviderRecovery(ctx context.Context, q store.Querier) error {
	var ok bool
	err := q.QueryRow(ctx, `SELECT
 (SELECT count(*) FROM provider_session_recovery_episodes)=3 AND (SELECT count(*) FROM provider_session_recovery_attempts)=14
 AND (SELECT count(*) FROM provider_session_recovery_episodes WHERE resolved_at IS NULL)=2
 AND EXISTS(SELECT FROM provider_session_recovery_episodes e JOIN provider_admission_ports p USING(network,provider,port_id) WHERE e.state='retrying' AND e.attempts=3 AND e.predecessor_owner=repeat('1',32) AND e.predecessor_token=40 AND e.candidate_owner=repeat('2',32) AND e.candidate_token=43 AND p.lease_owner=e.candidate_owner AND p.lease_token=e.candidate_token AND e.next_retry_at=e.updated_at AND p.cooldown_until<e.next_retry_at)
 AND EXISTS(SELECT FROM provider_session_recovery_episodes e JOIN provider_admission_ports p USING(network,provider,port_id) WHERE e.state='escalated' AND e.attempts=8 AND e.predecessor_owner=repeat('5',32) AND e.predecessor_token=70 AND e.candidate_token=78 AND p.lease_token=78 AND p.lease_owner=e.candidate_owner AND e.escalated_at IS NOT NULL AND e.next_retry_at=e.escalated_at+interval '5 minutes')
 AND EXISTS(SELECT FROM provider_session_recovery_episodes e JOIN provider_admission_ports p USING(network,provider,port_id) JOIN provider_session_recovery_attempts ready ON ready.episode_id=e.id AND ready.token=e.candidate_token JOIN provider_session_recovery_attempts prior ON prior.episode_id=e.id AND prior.token=e.candidate_token-1 WHERE e.state='resolved' AND e.attempts=3 AND e.predecessor_token=90 AND e.candidate_token=93 AND e.resolved_at>=ready.finished_at AND e.next_retry_at=prior.finished_at+make_interval(secs=>provider_session_recovery_delay(e.attempts-1)/1000.0) AND ready.started_at>=e.next_retry_at AND p.lease_owner='' AND p.lease_token=e.candidate_token AND p.usable_until>=ready.finished_at AND p.expires_at=p.usable_until+interval '2 seconds')
 AND NOT EXISTS(SELECT FROM provider_admission_ports WHERE sessions_admitted<>lease_token)
 AND NOT EXISTS(SELECT FROM (SELECT a.token,a.started_at,a.finished_at,e.created_at,e.updated_at,e.predecessor_token,lag(a.finished_at) OVER(PARTITION BY a.episode_id ORDER BY a.token) AS previous_finished,lag(a.outcomes) OVER(PARTITION BY a.episode_id ORDER BY a.token) AS previous_outcomes,row_number() OVER(PARTITION BY a.episode_id ORDER BY a.token) AS ordinal FROM provider_session_recovery_attempts a JOIN provider_session_recovery_episodes e ON e.id=a.episode_id) h WHERE h.finished_at IS NULL OR h.finished_at<h.started_at OR h.started_at<h.created_at OR h.finished_at>h.updated_at OR h.token<>h.predecessor_token+h.ordinal OR h.started_at<h.previous_finished+make_interval(secs=>greatest(provider_session_recovery_delay(h.ordinal-1)/1000.0,CASE WHEN 'throttled'=ANY(h.previous_outcomes) THEN 30 ELSE 0 END,CASE WHEN h.previous_outcomes && ARRAY['auth','protocol']::text[] THEN 300 ELSE 0 END)))
 AND NOT EXISTS(SELECT FROM provider_session_recovery_episodes e WHERE (SELECT count(*) FROM provider_session_recovery_attempts a WHERE a.episode_id=e.id)<>e.attempts OR NOT EXISTS(SELECT FROM provider_session_recovery_attempts a WHERE a.episode_id=e.id AND a.token=e.candidate_token AND a.owner=e.candidate_owner))
 AND EXISTS(SELECT FROM provider_session_recovery_attempts a JOIN provider_session_recovery_episodes e ON e.id=a.episode_id WHERE e.state='retrying' AND a.token=e.candidate_token AND a.outcomes=ARRAY['transport','close_failed'] AND e.next_retry_at=a.finished_at+interval '4 seconds')
 AND EXISTS(SELECT FROM provider_session_recovery_attempts a JOIN provider_session_recovery_episodes e ON e.id=a.episode_id JOIN provider_admission_ports p USING(network,provider,port_id) WHERE e.state='escalated' AND a.token=e.candidate_token AND a.outcomes=ARRAY['throttled','transport'] AND p.cooldown_until>=a.finished_at+interval '30 seconds' AND e.next_retry_at>=a.finished_at+interval '5 minutes')
 AND EXISTS(SELECT FROM provider_session_recovery_attempts a JOIN provider_session_recovery_episodes e ON e.id=a.episode_id WHERE e.state='resolved' AND a.token=e.candidate_token AND a.outcomes=ARRAY['ready'])
 AND EXISTS(SELECT FROM provider_admission_ports WHERE provider='utxorpc' AND lease_owner=repeat('9',32) AND lease_token=12)
 AND EXISTS(SELECT FROM indexer_jobs WHERE id=$1 AND queue=$2 AND idempotency_key='local-provider-deferred-313' AND claim_token=81 AND attempts=3 AND max_attempts=8 AND finished_at IS NULL AND locked_until IS NULL AND last_error='provider temporarily unavailable; retry scheduled' AND run_at>created_at AND payload->>'kind'='local-provider-recovery' AND payload->>'windowId'='local-window' AND payload->>'signedIntentBodyHash'=repeat('d',64))`, recoveryJob, recoveryQueue).Scan(&ok)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("migration041 recovery/deferred-job fixture invariant failed")
	}
	return nil
}

// Mutations use the actual equality and semantic guards in rolled-back local
// transactions. No nextval/setval occurs here: sequences do not roll back.
func recoveryMutationControls(ctx context.Context, p *pgxpool.Pool) ([]string, error) {
	baseline, err := Capture(ctx, p)
	if err != nil {
		return nil, err
	}
	var checked []string
	for _, c := range []struct{ name, sql, sqlState string }{
		{"missing unresolved episode/history", `DELETE FROM provider_session_recovery_episodes WHERE state='retrying'`, ""},
		{"reset backoff", `UPDATE provider_session_recovery_episodes SET next_retry_at='epoch' WHERE state='escalated'`, ""},
		{"changed immutable predecessor", `UPDATE provider_session_recovery_episodes SET predecessor_token=1 WHERE state='retrying'`, ""},
		{"lost failure outcome", `UPDATE provider_session_recovery_attempts SET outcomes='{}' WHERE token=78`, ""},
		{"reset deferred claim/budget", `UPDATE indexer_jobs SET claim_token=1,attempts=0,last_error=NULL,run_at='epoch' WHERE id='` + recoveryJob + `'`, ""},
		{"shortened throttle cooldown", `UPDATE provider_admission_ports p SET cooldown_until=a.finished_at+interval '29 seconds' FROM provider_session_recovery_episodes e JOIN provider_session_recovery_attempts a ON a.episode_id=e.id AND a.token=e.candidate_token WHERE e.state='escalated' AND p.network=e.network AND p.provider=e.provider AND p.port_id=e.port_id`, ""},
		{"resolved backoff reset at ready", `UPDATE provider_session_recovery_episodes SET next_retry_at=resolved_at WHERE state='resolved'`, ""},
		{"overlapping candidate history", `UPDATE provider_session_recovery_attempts a SET started_at=prior.finished_at-interval '1 millisecond' FROM provider_session_recovery_attempts prior WHERE a.episode_id=prior.episode_id AND a.token=42 AND prior.token=41`, ""},
		{"nonoverlapping retry before backoff", `UPDATE provider_session_recovery_attempts a SET started_at=prior.finished_at+interval '500 milliseconds' FROM provider_session_recovery_attempts prior WHERE a.episode_id=prior.episode_id AND a.token=42 AND prior.token=41`, ""},
		{"ready before retained prior backoff", `UPDATE provider_session_recovery_attempts a SET started_at=prior.finished_at+interval '1 second' FROM provider_session_recovery_attempts prior WHERE a.episode_id=prior.episode_id AND a.token=93 AND prior.token=92`, ""},
		{"attempt foreign key", `UPDATE provider_session_recovery_attempts SET episode_id=-1 WHERE token=43`, "23503"},
		{"one open episode", `INSERT INTO provider_session_recovery_episodes(id,network,provider,port_id,predecessor_owner,predecessor_token,state) OVERRIDING SYSTEM VALUE SELECT 99999,network,provider,port_id,predecessor_owner,predecessor_token,'retrying' FROM provider_session_recovery_episodes WHERE state='retrying'`, "23505"},
	} {
		tx, err := p.Begin(ctx)
		if err != nil {
			return checked, err
		}
		_, mutate := tx.Exec(ctx, c.sql)
		if c.sqlState != "" {
			var native *pgconn.PgError
			if !errors.As(mutate, &native) || native.Code != c.sqlState {
				tx.Rollback(ctx)
				return checked, fmt.Errorf("recovery control not refused: %s", c.name)
			}
		} else {
			if mutate != nil {
				tx.Rollback(ctx)
				return checked, mutate
			}
			changed, err := Capture(ctx, tx)
			if err != nil {
				tx.Rollback(ctx)
				return checked, err
			}
			if Equal(baseline, changed) == nil || checkProviderRecovery(ctx, tx) == nil {
				tx.Rollback(ctx)
				return checked, fmt.Errorf("recovery mutation escaped guard: %s", c.name)
			}
		}
		if err := tx.Rollback(ctx); err != nil {
			return checked, err
		}
		after, err := Capture(ctx, p)
		if err != nil {
			return checked, err
		}
		if err = Equal(baseline, after); err != nil {
			return checked, fmt.Errorf("recovery control rollback changed state: %s: %w", c.name, err)
		}
		checked = append(checked, c.name)
	}
	return checked, nil
}

func recoveryRoleChecks(ctx context.Context, p *pgxpool.Pool) error {
	// SET LOCAL ROLE exercises native scoped authority while preserving cutover's
	// NOLOGIN barrier. Existing roleChecks separately proves actual login paths.
	var port string
	if err := p.QueryRow(ctx, `SELECT port_id FROM provider_session_recovery_episodes WHERE state='retrying'`).Scan(&port); err != nil {
		return err
	}
	for _, role := range []string{"aggro_api", "aggro_authorizer", "aggro_indexer", "aggro_operator", "aggro_console_web", "aggro_console_collector", "aggro_capacity_controller"} {
		mutator := role == "aggro_api" || role == "aggro_authorizer" || role == "aggro_indexer" || role == "aggro_operator"
		metrics := mutator || role == "aggro_console_collector"
		probes := []struct {
			q       string
			allow   bool
			boolean *bool
		}{
			{`SELECT allowed FROM provider_ogmios_session_admit('cancel','mainnet','ogmios','` + port + `',repeat('a',32),0::smallint,0::bigint,12000,1000,2000)`, mutator, boolAddress(true)},
			{`SELECT provider_ogmios_session_outcome('mainnet','ogmios','` + port + `',repeat('2',32),43,'transport')`, mutator, boolAddress(true)},
			{`SELECT allowed FROM provider_session_admit('release','mainnet','ogmios','` + port + `',repeat('2',32),0::smallint,43::bigint,12000,1000,2000)`, mutator, boolAddress(false)},
			{`SELECT * FROM provider_session_recovery_metrics()`, metrics, nil},
			{`SELECT console_observe.runtime_provider_recovery()`, role == "aggro_console_collector", nil},
			{`SELECT * FROM provider_session_recovery_episodes`, false, nil},
			{`UPDATE provider_session_recovery_episodes SET attempts=0`, false, nil},
			{`DELETE FROM provider_session_recovery_attempts`, false, nil},
			{`UPDATE provider_admission_ports SET lease_owner=''`, false, nil},
			{`SELECT provider_session_recovery_prune()`, false, nil},
			{`SELECT provider_session_recovery_failure(1,43,'transport')`, false, nil},
			{`SELECT * FROM provider_session_admit_conservative('release','mainnet','ogmios','` + port + `',repeat('2',32),0::smallint,43::bigint,12000,1000,2000)`, false, nil},
			{`SELECT provider_session_confirm_terminated('mainnet','ogmios','` + port + `',repeat('2',32),43,true,repeat('b',64))`, false, nil},
			{`SELECT provider_session_confirm_terminated_conservative('mainnet','ogmios','` + port + `',repeat('2',32),43,true,repeat('b',64))`, false, nil},
		}
		for _, probe := range probes {
			tx, err := p.Begin(ctx)
			if err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, `SET LOCAL ROLE `+pgx.Identifier{role}.Sanitize()); err != nil {
				tx.Rollback(ctx)
				return err
			}
			if probe.allow && probe.boolean != nil {
				var got bool
				err = tx.QueryRow(ctx, probe.q).Scan(&got)
				if err == nil && got != *probe.boolean {
					err = errors.New("fixed routine changed its expected guarded outcome")
				}
			} else {
				_, err = tx.Exec(ctx, probe.q)
			}
			rollback := tx.Rollback(ctx)
			if rollback != nil {
				return rollback
			}
			if probe.allow && err != nil {
				return fmt.Errorf("recovery role positive %s: %w", role, err)
			}
			if !probe.allow {
				var native *pgconn.PgError
				if !errors.As(err, &native) || native.Code != "42501" {
					return fmt.Errorf("recovery role denial not proved: %s", role)
				}
			}
		}
	}
	// Even the local schema owner may not clear an open automatic tombstone via
	// the separate manual-confirmation API. No physical receipt is fabricated.
	tx, err := p.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var allowed bool
	if err := tx.QueryRow(ctx, `SELECT provider_session_confirm_terminated('mainnet','ogmios',$1,repeat('2',32),43,true,repeat('b',64))`, port).Scan(&allowed); err != nil || allowed {
		return errors.New("manual confirmation bypassed open automatic episode")
	}
	return tx.Rollback(ctx)
}

func boolAddress(v bool) *bool { return &v }

type recoveryBefore struct {
	Origin                              string
	Port                                store.AdmissionPort
	PortJSON, EpisodeJSON, WaiterJSON   string
	JobJSON, SignedCBOR                 string
	CandidateOwner                      string
	CandidateToken, Attempts, EpisodeID int64
	JobToken, WaiterSequence            int64
	JobAttempts                         int
	RetryAt, Cooldown, Expires, RunAt   time.Time
	NativeNow, Due                      time.Time
}

func recoveryBeforeState(ctx context.Context, q store.Querier) (recoveryBefore, error) {
	var s recoveryBefore
	if err := q.QueryRow(ctx, `SELECT payload->>'providerOrigin' FROM indexer_jobs WHERE id=$1`, recoveryJob).Scan(&s.Origin); err != nil {
		return s, err
	}
	p, err := recoveryPort(s.Origin)
	if err != nil {
		return s, err
	}
	s.Port = p
	err = q.QueryRow(ctx, `SELECT to_jsonb(p)::text,to_jsonb(e)::text,to_jsonb(j)::text,e.id,e.candidate_owner,e.candidate_token,e.attempts,e.next_retry_at,p.cooldown_until,p.expires_at,j.run_at,j.claim_token,j.attempts,clock_timestamp(),greatest(e.next_retry_at,p.cooldown_until,p.expires_at,j.run_at) FROM provider_admission_ports p JOIN provider_session_recovery_episodes e USING(network,provider,port_id) CROSS JOIN indexer_jobs j WHERE p.network=$1 AND p.provider=$2 AND p.port_id=$3 AND e.state='retrying' AND e.resolved_at IS NULL AND j.id=$4`, p.Network, p.Provider, p.ID, recoveryJob).Scan(&s.PortJSON, &s.EpisodeJSON, &s.JobJSON, &s.EpisodeID, &s.CandidateOwner, &s.CandidateToken, &s.Attempts, &s.RetryAt, &s.Cooldown, &s.Expires, &s.RunAt, &s.JobToken, &s.JobAttempts, &s.NativeNow, &s.Due)
	if err != nil {
		return s, err
	}
	if err = q.QueryRow(ctx, `SELECT to_jsonb(w)::text FROM provider_admission_waiters w WHERE network=$1 AND provider=$2 AND port_id=$3 AND owner=repeat('4',32) AND expires_at<clock_timestamp()`, p.Network, p.Provider, p.ID).Scan(&s.WaiterJSON); err != nil {
		return s, err
	}
	if err = q.QueryRow(ctx, `SELECT signed_cbor FROM fee_authorizations WHERE body_hash=repeat('d',64) AND state='submitted' AND wallet_cbor='d8799f00ff' AND authorization_witness='fixture-witness' AND lease_token='retained-claim'`).Scan(&s.SignedCBOR); err != nil || s.SignedCBOR != "d8799f1800ff" {
		return s, errors.New("original submitted synthetic signed intent differs")
	}
	var called bool
	if err = q.QueryRow(ctx, `SELECT last_value,is_called FROM provider_admission_waiters_sequence_seq`).Scan(&s.WaiterSequence, &called); err != nil || !called {
		return s, errors.New("transferred waiter sequence state missing")
	}
	return s, nil
}

func recoveryWait(ctx context.Context, nativeNow, due time.Time) (time.Duration, error) {
	wait := max(time.Duration(0), due.Sub(nativeNow))
	if nativeNow.IsZero() || due.IsZero() || wait > 3*time.Second {
		return 0, errors.New("persisted recovery deadline exceeds bounded local continuation wait")
	}
	if wait == 0 {
		return 0, nil
	}
	started := time.Now()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return 0, ctx.Err()
	case <-timer.C:
		return time.Since(started), nil
	}
}

type recoveryPeer struct {
	connections, genesis, submissions atomic.Int32
	failure                           chan string
	signed                            string
}

func (p *recoveryPeer) fail(why string) {
	select {
	case p.failure <- why:
	default:
	}
}
func (p *recoveryPeer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || host != "127.0.0.1" || p.connections.Add(1) != 1 {
		p.fail("unexpected local peer connection")
		http.Error(w, "refused", http.StatusForbidden)
		return
	}
	socket, err := websocket.Accept(w, r, nil)
	if err != nil {
		p.fail("local upgrade failed")
		return
	}
	defer socket.CloseNow()
	socket.SetReadLimit(4096)
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	for {
		_, body, err := socket.Read(ctx)
		if err != nil {
			return
		}
		var req struct {
			ID     int             `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if len(body) > 4096 || json.Unmarshal(body, &req) != nil || req.ID < 1 {
			p.fail("invalid local request")
			return
		}
		switch req.Method {
		case "queryNetwork/genesisConfiguration":
			var params struct {
				Era string `json:"era"`
			}
			if json.Unmarshal(req.Params, &params) != nil || params.Era != "shelley" || p.genesis.Add(1) != 1 {
				p.fail("same-socket network proof differs")
				return
			}
			if err := socket.Write(ctx, websocket.MessageText, store.JSON(store.Document{"id": req.ID, "result": store.Document{"networkMagic": recoveryMagic}})); err != nil {
				return
			}
		case "submitTransaction":
			var params struct {
				Transaction struct {
					CBOR string `json:"cbor"`
				} `json:"transaction"`
			}
			if json.Unmarshal(req.Params, &params) != nil || params.Transaction.CBOR != p.signed || p.genesis.Load() != 1 || p.submissions.Add(1) != 1 {
				p.fail("synthetic submission bytes/replay differ")
			}
			// Actual local dispatch is observed; no acknowledgement is sent. This
			// cannot establish a real ledger outcome or authorize resubmission.
			return
		default:
			p.fail("unexpected local RPC method")
			return
		}
	}
}

// Continue only after complete pre-continuation equality. Admin capture and one
// real scoped indexer pool remain distinct; every runtime write uses that pool.
func continueProviderRecovery(ctx context.Context, capture, runtime *pgxpool.Pool) (*RecoveryContinuation, error) {
	if err := checkProviderRecovery(ctx, capture); err != nil {
		return nil, err
	}
	s, err := recoveryBeforeState(ctx, capture)
	if err != nil {
		return nil, err
	}
	r := &RecoveryContinuation{Kind: "local-loopback-restored-recovery", EpisodeID: s.EpisodeID, PortID: s.Port.ID, PredecessorToken: 40, PriorCandidateToken: s.CandidateToken, PriorAttempts: s.Attempts, PersistedRetryAt: s.RetryAt, PersistedCooldownUntil: s.Cooldown, PersistedLeaseExpiresAt: s.Expires, PersistedJobRunAt: s.RunAt, PriorJobToken: s.JobToken, JobDataErrorAttempts: s.JobAttempts}
	if r.Before, err = Capture(ctx, capture); err != nil {
		return r, err
	}
	var role string
	if err := runtime.QueryRow(ctx, `SELECT current_user,pg_backend_pid()`).Scan(&role, &r.SQLBackendPID); err != nil || role != "aggro_indexer" || runtime.Config().MaxConns != 1 {
		return r, errors.New("one scoped indexer SQL lineage required")
	}
	waited, err := recoveryWait(ctx, s.NativeNow, s.Due)
	if err != nil {
		return r, err
	}
	r.WaitedMilliseconds = waited.Milliseconds()
	listener, err := net.Listen("tcp4", s.Origin)
	if err != nil {
		return r, errors.New("frozen local provider origin unavailable; no new port budget selected")
	}
	peer := &recoveryPeer{signed: s.SignedCBOR, failure: make(chan string, 1)}
	server := &http.Server{Handler: peer, ReadHeaderTimeout: time.Second}
	defer server.Close()
	go server.Serve(listener)
	client := provider.New(config.Config{Public: config.Public{Network: "mainnet", NetworkMagic: recoveryMagic}, OgmiosURL: "http://" + s.Origin, ProviderAdmission: config.ProviderAdmission{Required: true, SessionHold: 8 * time.Second, QueueWait: 3 * time.Second, ReconnectGrace: 2 * time.Second}})
	client.HTTP.Transport = &http.Transport{Proxy: nil, DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		if network != "tcp" || address != s.Origin {
			return nil, errors.New("unexpected local provider route")
		}
		return (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "tcp4", address)
	}}
	defer client.HTTP.CloseIdleConnections()
	db := &store.DB{Pool: runtime}
	client.ConfigureAdmission(db)
	q := queue.Queue{DB: db}
	j, err := q.Claim(ctx, recoveryQueue)
	if err != nil || j == nil || j.ID != recoveryJob || j.Token != s.JobToken+1 || j.Attempts != s.JobAttempts+1 {
		return r, errors.New("restored deferred job did not claim exactly once without resetting budget")
	}
	returned := false
	defer func() {
		if !returned {
			q.Abandon(ctx, j)
		}
	}()
	r.SuccessorJobToken = j.Token
	called := false
	err = q.Commit(ctx, &queue.Job{ID: j.ID, Queue: j.Queue, Token: s.JobToken}, func(pgx.Tx) error { called = true; return nil })
	if !errors.Is(err, queue.ErrLostClaim) || called {
		return r, errors.New("stale transferred job callback was not fenced")
	}
	r.StaleClaimRejected = true
	session, err := client.Connect(provider.WithAdmissionClass(ctx, provider.AdmissionIngestion))
	if err != nil {
		return r, err
	}
	defer session.Close()
	stale := store.ProviderSessionRequest{Port: s.Port, Owner: s.CandidateOwner, Token: s.CandidateToken, Wait: 3 * time.Second, Hold: 8 * time.Second, Grace: 2 * time.Second}
	if err = db.ProviderSessionOutcome(ctx, stale, "ready"); !errors.Is(err, store.ErrProviderSessionOutcomeStale) {
		return r, errors.New("stale transferred outcome resolved successor")
	}
	if err = db.ProviderSessionOutcome(ctx, stale, "transport"); !errors.Is(err, store.ErrProviderSessionOutcomeStale) {
		return r, errors.New("stale transferred failure changed successor")
	}
	r.StaleOutcomeRejected = true
	for _, action := range []string{"check", "release"} {
		if d, err := db.ProviderSession(ctx, action, stale); err != nil || d.Allowed {
			return r, errors.New("stale transferred lease retained authority")
		}
	}
	contender := stale
	contender.Owner = strings.Repeat("a", 32)
	contender.Token = 0
	if d, err := db.ProviderSession(ctx, "take", contender); err != nil || d.Allowed {
		return r, errors.New("parallel logical successor was admitted")
	}
	if _, err = db.ProviderSession(ctx, "cancel", contender); err != nil {
		return r, err
	}
	utxo := stale
	utxo.Port = store.AdmissionPort{Network: "mainnet", Provider: "utxorpc", ID: strings.Repeat("c", 64)}
	utxo.Owner = strings.Repeat("b", 32)
	utxo.Token = 0
	if d, err := db.ProviderSession(ctx, "take", utxo); err != nil || d.Allowed || d.Recovering {
		return r, errors.New("restored UTxORPC holder automatically replaced")
	}
	if _, err = db.ProviderSession(ctx, "cancel", utxo); err != nil {
		return r, err
	}
	var response any
	err = session.CallInto(ctx, "submitTransaction", store.Document{"transaction": store.Document{"cbor": s.SignedCBOR}}, &response)
	if err == nil {
		return r, errors.New("synthetic uncertain submission unexpectedly acknowledged")
	}
	if _, retry := provider.AdmissionRetryDelay(err); retry {
		return r, errors.New("possibly dispatched synthetic transaction was classified as safe dependency retry")
	}
	session.Close()
	if err = q.Abandon(ctx, j); err != nil {
		return r, err
	}
	returned = true
	select {
	case why := <-peer.failure:
		return r, errors.New(why)
	default:
	}
	r.PeerConnections, r.NetworkProofCalls, r.SubmissionDispatches = peer.connections.Load(), peer.genesis.Load(), peer.submissions.Load()
	if r.PeerConnections != 1 || r.NetworkProofCalls != 1 || r.SubmissionDispatches != 1 {
		return r, errors.New("local recovery peer/proof/submission counts differ")
	}
	raw, err := hex.DecodeString(s.SignedCBOR)
	if err != nil {
		return r, err
	}
	sum := sha256.Sum256(raw)
	r.SignedCBORSHA256 = hex.EncodeToString(sum[:])
	if err = checkRecoveryDelta(ctx, capture, s, r); err != nil {
		return r, err
	}
	if r.After, err = Capture(ctx, capture); err != nil {
		return r, err
	}
	normalized, err := normalizedRecovery(ctx, capture, s, r)
	if err != nil {
		return r, err
	}
	if err = Equal(r.Before, normalized); err != nil {
		return r, fmt.Errorf("continuation changed an unapproved row/column/catalog: %w", err)
	}
	return r, nil
}

// Applied041 evaluates the two episode clocks independently. Both must follow
// the completed attempt, but neither is evidence of the other's ordering.
func recoveryReadyClocksValid(created, finished, updated, resolved time.Time) bool {
	return !created.IsZero() && !finished.IsZero() && !updated.IsZero() && !resolved.IsZero() &&
		!finished.Before(created) && !updated.Before(finished) && !resolved.Before(finished)
}

func checkRecoveryDelta(ctx context.Context, q store.Querier, s recoveryBefore, r *RecoveryContinuation) error {
	var ok bool
	var created, updated, resolved, finished time.Time
	if err := q.QueryRow(ctx, `SELECT e.candidate_token,e.attempts,e.created_at,e.updated_at,e.resolved_at,a.finished_at,
 e.state='resolved' AND e.resolved_at IS NOT NULL AND e.candidate_owner ~ '^[a-f0-9]{32}$' AND e.candidate_owner<>$2
 AND e.candidate_token=$3+1 AND e.attempts=$4+1 AND e.next_retry_at=$5 AND e.predecessor_token=40 AND e.predecessor_owner=repeat('1',32)
 AND a.started_at<=a.finished_at AND a.started_at>=greatest($5,$6,$7)
 AND a.owner=e.candidate_owner AND a.outcomes=ARRAY['ready'] AND cardinality(a.outcomes)=1
 AND p.lease_owner='' AND p.lease_token=e.candidate_token AND p.lease_class=0 AND p.last_class=0
 AND p.usable_until>=a.finished_at AND p.usable_until<=clock_timestamp() AND p.expires_at=p.usable_until+interval '2 seconds'
 AND p.cooldown_until=$6 AND p.sessions_admitted=($8::jsonb->>'sessions_admitted')::bigint+1
 AND p.protocol_calls=($8::jsonb->>'protocol_calls')::bigint+2 AND p.protocol_messages=($8::jsonb->>'protocol_messages')::bigint+3
 FROM provider_session_recovery_episodes e JOIN provider_admission_ports p USING(network,provider,port_id) JOIN provider_session_recovery_attempts a ON a.episode_id=e.id AND a.token=e.candidate_token WHERE e.id=$1`, s.EpisodeID, s.CandidateOwner, s.CandidateToken, s.Attempts, s.RetryAt, s.Cooldown, s.Expires, s.PortJSON).Scan(&r.SuccessorToken, &r.SuccessorAttempts, &created, &updated, &resolved, &finished, &ok); err != nil || !ok || !recoveryReadyClocksValid(created, finished, updated, resolved) {
		return errors.New("restored recovery successor changed predecessor/backoff/history or exceeded one candidate")
	}
	if err := q.QueryRow(ctx, `SELECT claim_token=$2+1 AND attempts=$3 AND max_attempts=8 AND locked_until IS NULL AND finished_at IS NULL AND run_at=$4 AND last_error='provider temporarily unavailable; retry scheduled' AND payload=$5::jsonb->'payload' AND idempotency_key=$5::jsonb->>'idempotency_key' FROM indexer_jobs WHERE id=$1`, recoveryJob, s.JobToken, s.JobAttempts, s.RunAt, s.JobJSON).Scan(&ok); err != nil || !ok {
		return errors.New("deferred job lost exact run_at/payload/idempotency/window/attempt budget")
	}
	if err := q.QueryRow(ctx, `SELECT last_value=$1+3 AND is_called FROM provider_admission_waiters_sequence_seq`, s.WaiterSequence).Scan(&ok); err != nil || !ok {
		return errors.New("waiter sequence did not account for exactly three runtime registrations")
	}
	if err := q.QueryRow(ctx, `SELECT NOT EXISTS(SELECT FROM provider_admission_waiters) AND (SELECT count(*) FROM provider_session_recovery_attempts)=15 AND (SELECT count(*) FROM provider_session_recovery_episodes)=3`).Scan(&ok); err != nil || !ok {
		return errors.New("extra successor/history/waiter state appeared")
	}
	return nil
}

// Reconstruct the original snapshot with only measured successor deltas undone:
// one port's lifecycle/call counters; one episode's candidate/resolution fields;
// its one new attempt; the one expired waiter removed by admission; the existing
// job's advanced token; and exactly three sequence registrations. Existing
// deadlines, predecessors, history rows and every other row remain compared.
func normalizedRecovery(ctx context.Context, p *pgxpool.Pool, s recoveryBefore, r *RecoveryContinuation) (Snapshot, error) {
	result, err := Capture(ctx, p)
	if err != nil {
		return result, err
	}
	cte := `WITH port_patch AS(SELECT jsonb_object_agg(key,value) AS v FROM jsonb_each($1::jsonb) WHERE key IN('lease_owner','lease_token','lease_class','last_class','usable_until','expires_at','sessions_admitted','protocol_calls','protocol_messages')),
 episode_patch AS(SELECT jsonb_object_agg(key,value) AS v FROM jsonb_each($2::jsonb) WHERE key IN('state','attempts','candidate_owner','candidate_token','updated_at','resolved_at')),
 ports AS(SELECT to_jsonb(p)||CASE WHEN p.port_id=$3 AND p.provider='ogmios' THEN (SELECT v FROM port_patch) ELSE '{}'::jsonb END AS v FROM provider_admission_ports p),
 episodes AS(SELECT to_jsonb(e)||CASE WHEN e.id=$4 THEN (SELECT v FROM episode_patch) ELSE '{}'::jsonb END AS v FROM provider_session_recovery_episodes e),
 attempts AS(SELECT to_jsonb(a) AS v FROM provider_session_recovery_attempts a WHERE NOT(a.episode_id=$4 AND a.token=$5)),
 waiters AS(SELECT to_jsonb(w) AS v FROM provider_admission_waiters w UNION ALL SELECT $6::jsonb),
 jobs AS(SELECT to_jsonb(j)||CASE WHEN j.id=$7::uuid THEN jsonb_build_object('claim_token',$8::bigint) ELSE '{}'::jsonb END AS v FROM indexer_jobs j) `
	args := []any{s.PortJSON, s.EpisodeJSON, s.Port.ID, s.EpisodeID, r.SuccessorToken, s.WaiterJSON, recoveryJob, s.JobToken}
	for key, query := range map[string]string{
		"public.provider_admission_ports":           `SELECT v::text FROM ports ORDER BY v::text`,
		"public.provider_session_recovery_episodes": `SELECT v::text FROM episodes ORDER BY v::text`,
		"public.provider_session_recovery_attempts": `SELECT v::text FROM attempts ORDER BY v::text`,
		"public.provider_admission_waiters":         `SELECT v::text FROM waiters ORDER BY v::text`,
		"public.indexer_jobs":                       `SELECT v::text FROM jobs ORDER BY v::text`,
	} {
		if result.Tables[key], err = fingerprint(ctx, p, cte+query, args...); err != nil {
			return result, err
		}
	}
	for key, query := range map[string]string{
		"providerRecovery":    `SELECT jsonb_build_array('port',v)::text FROM ports UNION ALL SELECT jsonb_build_array('episode',v)::text FROM episodes UNION ALL SELECT jsonb_build_array('attempt',v)::text FROM attempts UNION ALL SELECT jsonb_build_array('waiter',v)::text FROM waiters ORDER BY 1`,
		"providerDeferredJob": `SELECT v::text FROM jobs WHERE v->>'id'=($7::uuid)::text ORDER BY 1`,
	} {
		if result.Invariants[key], err = fingerprint(ctx, p, cte+query, args...); err != nil {
			return result, err
		}
	}
	claims := strings.Replace(invariantQueries["claimsAndWindows"], "claim_token,", `CASE WHEN id=$1::uuid THEN $2::bigint ELSE claim_token END,`, 1)
	if result.Invariants["claimsAndWindows"], err = fingerprint(ctx, p, claims, recoveryJob, s.JobToken); err != nil {
		return result, err
	}
	// The exact native +3 increment was checked above; do not call nextval here.
	result.Catalog["sequence:provider_admission_waiters_sequence_seq"] = r.Before.Catalog["sequence:provider_admission_waiters_sequence_seq"]
	return result, nil
}
