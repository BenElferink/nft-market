package admin

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

// Pipeline IDs are opaque UI handles, not authority. Every request is resolved
// through the same bounded safe views as the owner console's stored snapshots.
type PipelineRelation struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Kind  string `json:"kind"`
}
type PipelineNode struct {
	ID          string              `json:"id"`
	Kind        string              `json:"kind"`
	Label       string              `json:"label"`
	State       string              `json:"state"`
	HasChildren bool                `json:"hasChildren"`
	Metrics     map[string]*float64 `json:"metrics"`
	Relations   []PipelineRelation  `json:"relations"`
	Details     map[string]any      `json:"details"`
}
type PipelinePage struct {
	Items      []PipelineNode `json:"items"`
	NextCursor *string        `json:"nextCursor"`
}
type PipelineEdge struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Label string `json:"label"`
}
type PipelineTopology struct {
	Stages []PipelineNode `json:"stages"`
	Edges  []PipelineEdge `json:"edges"`
}
type pipelineIdentity struct {
	Kind string `json:"k"`
	Key  string `json:"v"`
	Aux  string `json:"a"`
}
type pipelineCursor struct {
	Parent string           `json:"p"`
	State  string           `json:"s"`
	After  pipelineIdentity `json:"after"`
}

var ErrPipelineNotFound = pgx.ErrNoRows
var pipelineHash = regexp.MustCompile(`^[0-9a-f]{64}$`)
var pipelinePolicy = regexp.MustCompile(`^[0-9a-f]{56}$`)
var pipelineUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
var pipelineAddress = regexp.MustCompile(`^addr(_test)?1[0-9a-z]{20,200}$`)
var pipelineStages = []string{"history", "repair", "catalog", "market", "datum", "resync"}
var pipelineStates = map[string]bool{"": true, "ready": true, "leased": true, "delayed": true, "exhausted": true, "complete": true, "retryable": true, "parked": true, "resolved": true, "waiting": true, "outage": true, "idle": true, "active": true, "incomplete": true, "scanning": true, "projecting": true, "unknown": true, "unlinked": true, "superseded": true, "observed": true, "pending": true, "dormant": true}

func validPipelineIdentity(id pipelineIdentity) bool {
	if len(id.Key) > 512 || len(id.Aux) > 512 || strings.ContainsAny(id.Key+id.Aux, "\x00\r\n") {
		return false
	}
	switch id.Kind {
	case "stage":
		for _, stage := range pipelineStages {
			if id.Key == stage && id.Aux == "" {
				return true
			}
		}
		return false
	case "history", "repair":
		return id.Key == "cardano" && id.Aux == ""
	case "shard":
		n, e := strconv.Atoi(id.Key)
		return e == nil && n >= 0 && n <= 3 && strconv.Itoa(n) == id.Key && id.Aux == ""
	case "policy":
		return pipelinePolicy.MatchString(id.Key) && id.Aux == ""
	case "venue":
		return pipelineAddress.MatchString(id.Key) && id.Aux == ""
	case "resync":
		return pipelinePolicy.MatchString(id.Key) && pipelineAddress.MatchString(id.Aux)
	case "stream":
		if !pipelineAddress.MatchString(id.Key) {
			return false
		}
		parts := strings.Split(id.Aux, ":")
		return (len(parts) == 1 || (len(parts) == 2 && pipelinePolicy.MatchString(parts[1]))) && (parts[0] == "created" || parts[0] == "spent")
	case "job":
		return pipelineUUID.MatchString(id.Key) && id.Aux == ""
	case "datum":
		return pipelineHash.MatchString(id.Key) && id.Aux == ""
	case "window":
		return id.Key != "" && id.Aux == ""
	case "unlinked":
		return (id.Key == "catalog" || id.Key == "market") && id.Aux == ""
	}
	return false
}
func pipelineID(id pipelineIdentity) string {
	if id.Kind == "stage" {
		return "stage:" + id.Key
	}
	raw, _ := json.Marshal(id)
	return "p1." + base64.RawURLEncoding.EncodeToString(raw)
}
func parsePipelineID(raw string) (pipelineIdentity, error) {
	if len(raw) > 2048 {
		return pipelineIdentity{}, ErrInvalidObservationRequest
	}
	if strings.HasPrefix(raw, "stage:") {
		id := pipelineIdentity{Kind: "stage", Key: strings.TrimPrefix(raw, "stage:")}
		if validPipelineIdentity(id) {
			return id, nil
		}
		return pipelineIdentity{}, ErrInvalidObservationRequest
	}
	if !strings.HasPrefix(raw, "p1.") {
		return pipelineIdentity{}, ErrInvalidObservationRequest
	}
	b, e := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(raw, "p1."))
	if e != nil {
		return pipelineIdentity{}, ErrInvalidObservationRequest
	}
	var id pipelineIdentity
	if e = json.Unmarshal(b, &id); e != nil || !validPipelineIdentity(id) || pipelineID(id) != raw {
		return pipelineIdentity{}, ErrInvalidObservationRequest
	}
	return id, nil
}
func pipelineAfter(parent, state, cursor string) (pipelineIdentity, error) {
	if cursor == "" {
		return pipelineIdentity{}, nil
	}
	if len(cursor) > 2048 {
		return pipelineIdentity{}, ErrInvalidObservationRequest
	}
	raw, e := base64.RawURLEncoding.DecodeString(cursor)
	if e != nil {
		return pipelineIdentity{}, ErrInvalidObservationRequest
	}
	var c pipelineCursor
	if e = json.Unmarshal(raw, &c); e != nil || c.Parent != parent || c.State != state || !validPipelineIdentity(c.After) {
		return pipelineIdentity{}, ErrInvalidObservationRequest
	}
	return c.After, nil
}
func pipelineSelect() string {
	return `SELECT kind,key,aux,label,state,metrics,details,parent_kind,parent_key,parent_aux,has_children FROM console_observe.pipeline_nodes`
}
func readPipelineNode(rows pgx.Rows) (PipelineNode, pipelineIdentity, error) {
	n := PipelineNode{Metrics: map[string]*float64{}, Details: map[string]any{}, Relations: []PipelineRelation{}}
	var id, parent pipelineIdentity
	var metrics, details []byte
	err := rows.Scan(&id.Kind, &id.Key, &id.Aux, &n.Label, &n.State, &metrics, &details, &parent.Kind, &parent.Key, &parent.Aux, &n.HasChildren)
	if err != nil {
		return n, id, err
	}
	if !validPipelineIdentity(id) || !validPipelineIdentity(parent) {
		return n, id, errors.New("invalid persisted pipeline identity")
	}
	n.ID = pipelineID(id)
	n.Kind = id.Kind
	if err = json.Unmarshal(metrics, &n.Metrics); err != nil {
		return n, id, err
	}
	if err = json.Unmarshal(details, &n.Details); err != nil {
		return n, id, err
	}
	n.Relations = append(n.Relations, PipelineRelation{ID: pipelineID(parent), Kind: parent.Kind, Label: "Parent"})
	add := func(kind, key, aux, label string) {
		target := pipelineIdentity{Kind: kind, Key: key, Aux: aux}
		if !validPipelineIdentity(target) || target == id {
			return
		}
		for _, r := range n.Relations {
			if r.ID == pipelineID(target) {
				return
			}
		}
		n.Relations = append(n.Relations, PipelineRelation{ID: pipelineID(target), Kind: kind, Label: label})
	}
	text := func(k string) string { v, _ := n.Details[k].(string); return v }
	if n.Details["policyExists"] == true {
		policy := text("policyId")
		if policy == "" {
			policy = text("currentPolicy")
		}
		add("policy", policy, "", "Policy")
	}
	if n.Details["venueExists"] == true {
		add("venue", text("address"), "", "Venue")
	}
	if n.Details["windowExists"] == true {
		add("window", text("windowId"), "", "Window")
	}
	if id.Kind == "job" && text("datumHash") != "" && n.Details["datumExists"] == true {
		add("datum", text("datumHash"), "", "Datum")
	}
	return n, id, nil
}
func ReadPipelineChildren(ctx context.Context, db *store.DB, parent, cursor, state string, limit int) (PipelinePage, error) {
	out := PipelinePage{Items: []PipelineNode{}}
	id, err := parsePipelineID(parent)
	if err != nil || !pipelineStates[state] || limit < 1 || limit > 100 {
		return out, ErrInvalidObservationRequest
	}
	after, err := pipelineAfter(parent, state, cursor)
	if err != nil {
		return out, err
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	err = readOnly(ctx, db, func(tx pgx.Tx) error {
		// Hierarchy selectivity varies by parent and state. A generic cached
		// plan discards the measured expression statistics and can scan whole
		// historical venues after PostgreSQL's prepared-statement threshold.
		if _, e := tx.Exec(ctx, `SET LOCAL plan_cache_mode=force_custom_plan`); e != nil {
			return e
		}
		condition := `parent_kind=$1 AND parent_key=$2 AND parent_aux=$3`
		if id.Kind == "datum" {
			condition = `kind='job' AND details->>'datumHash'=$2 AND $1='datum' AND $3=''`
		}
		// Constant kind pruning prevents unrelated UNION branches from expanding
		// into every request's plan. These are implementation constants, never SQL input.
		kinds := map[string]string{"history": "'job'", "repair": "'job'", "shard": "'policy'", "policy": "'window','job'", "venue": "'stream'", "stream": "'window','job'", "window": "'job'", "datum": "'job'", "resync": "'stream'", "unlinked": "'policy','window','job'"}
		kindList := kinds[id.Kind]
		if id.Kind == "stage" {
			kindList = map[string]string{"history": "'history','job'", "repair": "'repair','job'", "catalog": "'shard','unlinked'", "market": "'venue','unlinked'", "datum": "'datum'", "resync": "'resync'"}[id.Key]
		}
		if kindList == "" {
			return nil
		}
		// Discovery/repair jobs fall back to the stage only while their persisted
		// cursor is absent; avoid resolving historical jobs when that parent exists.
		if id.Kind == "stage" && (id.Key == "history" || id.Key == "repair") {
			condition += ` AND (kind<>'job' OR NOT EXISTS(SELECT FROM console_observe.pipeline_nodes WHERE kind='` + id.Key + `'))`
		}
		// Drive high-cardinality branches from indexed safe links, then resolve
		// parent precedence and state in the lightweight safe candidate view.
		// Full node JSON and relation probes run only after the page is fixed.
		candidateFilter := ""
		switch id.Kind {
		case "policy":
			candidateFilter = `(kind='window' AND policy_id=$2 AND pipeline='chain') OR (kind='job' AND policy_id=$2)`
		case "datum":
			candidateFilter = `kind='job' AND datum_hash=$2`
			condition = `$1='datum' AND $3='' AND kind='job'`
		case "window":
			candidateFilter = `kind='job' AND window_id=$2`
		}
		pageSource := `console_observe.pipeline_nodes`
		if candidateFilter != "" {
			pageSource = `(SELECT * FROM console_observe.pipeline_candidates WHERE ` + candidateFilter + `) candidates`
		}
		if id.Kind == "history" || id.Kind == "repair" {
			historyKind := map[string]string{"history": "chain-discover", "repair": "chain-metadata-repair"}[id.Kind]
			pageSource = `(SELECT * FROM console_observe.pipeline_history_candidates WHERE work_kind='` + historyKind + `') history_candidates`
		} else if id.Kind == "stage" && (id.Key == "history" || id.Key == "repair") {
			pageSource = `(SELECT kind,key,aux,state,parent_kind,parent_key,parent_aux FROM console_observe.pipeline_nodes WHERE kind='` + id.Key + `' UNION ALL SELECT kind,key,aux,state,parent_kind,parent_key,parent_aux FROM console_observe.pipeline_history_candidates WHERE work_kind='` + map[string]string{"history": "chain-discover", "repair": "chain-metadata-repair"}[id.Key] + `') history_page`
		}
		// Materialize the identity page before JSON and relationship probes. A
		// UNION sort otherwise evaluates expensive details for every matching
		// policy before LIMIT, even though only 101 nodes can be returned.
		pageQuery := `SELECT kind,key,aux FROM ` + pageSource + ` WHERE kind IN (` + kindList + `) AND (` + condition + `) AND ($4='' OR state=$4) AND (kind,key,aux)>($5,$6,$7) ORDER BY kind,key,aux LIMIT $8`
		if id.Kind == "stream" {
			// Each kind is bounded by the known page limit. A computed remaining
			// LIMIT hides that bound from the planner and sorts every venue window.
			// Skip windows entirely when jobs fill the page; otherwise the final
			// identity-page limit discards at most one extra bounded window page.
			branch := func(kind, states, gate string) string {
				source := map[string]string{"job": "pipeline_stream_jobs", "window": "pipeline_stream_windows"}[kind]
				return `(SELECT kind,key,aux FROM console_observe.` + source + ` WHERE kind='` + kind + `' AND (` + gate + `) AND ($4='' OR $4 IN (` + states + `)) AND (` + condition + `) AND ($4='' OR state=$4) AND (kind,key,aux)>($5,$6,$7) ORDER BY key LIMIT $8)`
			}
			jobs := branch("job", "'ready','leased','delayed','exhausted','complete','retryable','parked','resolved','dormant'", "true")
			windows := branch("window", "'active','complete','superseded'", "(SELECT count(*) FROM stream_jobs)<$8")
			pageQuery = `WITH stream_jobs AS MATERIALIZED ` + jobs + ` SELECT kind,key,aux FROM (SELECT kind,key,aux FROM stream_jobs UNION ALL ` + windows + `) stream_page ORDER BY kind,key,aux LIMIT $8`
		}

		if id.Kind == "unlinked" {
			// Jobs, policies and windows are disjoint and already ordered by kind.
			// Keep each branch bounded to the capacity left by preceding kinds.
			branch := func(kind, states, limitSQL string) string {
				// Static kind-specific views preserve each ordered source path;
				// reading a filtered UNION view makes PostgreSQL sort the whole kind.
				source := map[string]string{"job": "pipeline_unlinked_jobs", "policy": "pipeline_unlinked_policies", "window": "pipeline_unlinked_windows"}[kind]
				nativeFilter := ""
				if kind == "job" {
					// Rare live/failure states must start from their native subsets,
					// rather than inspect completed history until a CASE matches.
					nativeFilter = ` AND ($4 NOT IN ('ready','leased','delayed','exhausted') OR unfinished)`
					if state == "retryable" || state == "parked" || state == "resolved" {
						source = "pipeline_unlinked_failures"
					}
				}
				return `(SELECT kind,key,aux FROM console_observe.` + source + ` WHERE kind='` + kind + `'` + nativeFilter + ` AND stage=$2 AND ($4='' OR $4 IN (` + states + `)) AND (` + condition + `) AND ($4='' OR state=$4) AND (kind,key,aux)>($5,$6,$7) ORDER BY key LIMIT ` + limitSQL + `)`
			}
			jobs := branch("job", "'ready','leased','delayed','exhausted','complete','retryable','parked','resolved','dormant'", "$8")
			policies := branch("policy", "'parked','complete','incomplete'", "GREATEST(0,$8-(SELECT count(*) FROM unlinked_jobs))")
			windows := branch("window", "'active','complete','superseded'", "GREATEST(0,$8-(SELECT count(*) FROM unlinked_jobs)-(SELECT count(*) FROM unlinked_policies))")
			pageQuery = `WITH unlinked_jobs AS MATERIALIZED ` + jobs + `, unlinked_policies AS MATERIALIZED ` + policies + ` SELECT kind,key,aux FROM (SELECT kind,key,aux FROM unlinked_jobs UNION ALL SELECT kind,key,aux FROM unlinked_policies UNION ALL ` + windows + `) unlinked_page ORDER BY kind,key,aux LIMIT $8`
		}

		query := `WITH page AS MATERIALIZED (` + pageQuery + `) SELECT n.* FROM page p CROSS JOIN LATERAL (` + pipelineSelect() + ` WHERE kind IN (` + kindList + `) AND kind=p.kind AND key=p.key AND aux=p.aux OFFSET 0) n ORDER BY n.kind,n.key,n.aux`
		rows, e := tx.Query(ctx, query, id.Kind, id.Key, id.Aux, state, after.Kind, after.Key, after.Aux, limit+1)
		if e != nil {
			return e
		}
		defer rows.Close()
		identities := []pipelineIdentity{}
		for rows.Next() {
			node, key, e := readPipelineNode(rows)
			if e != nil {
				return e
			}
			out.Items = append(out.Items, node)
			identities = append(identities, key)
		}
		if e = rows.Err(); e != nil {
			return e
		}
		if len(out.Items) > limit {
			out.Items = out.Items[:limit]
			raw, _ := json.Marshal(pipelineCursor{Parent: parent, State: state, After: identities[limit-1]})
			next := base64.RawURLEncoding.EncodeToString(raw)
			out.NextCursor = &next
		}
		rows.Close()
		return enrichPipelinePolicies(ctx, tx, out.Items)
	})
	if err == nil {
		err = enrichHistoryProgress(ctx, db, out.Items)
	}
	return out, err
}
func ReadPipelineDetail(ctx context.Context, db *store.DB, rawID string) (PipelineNode, error) {
	id, err := parsePipelineID(rawID)
	if err != nil {
		return PipelineNode{}, err
	}
	if id.Kind == "stage" {
		observation, e := ReadObservation(ctx, db, "pipeline")
		if e != nil {
			return PipelineNode{}, e
		}
		var data struct {
			Topology PipelineTopology `json:"topology"`
		}
		if e = json.Unmarshal(observation.Data, &data); e != nil {
			return PipelineNode{}, e
		}
		for _, node := range data.Topology.Stages {
			if node.ID == rawID {
				return node, nil
			}
		}
		return PipelineNode{}, ErrPipelineNotFound
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	var result PipelineNode
	err = readOnly(ctx, db, func(tx pgx.Tx) error {
		rows, e := tx.Query(ctx, pipelineSelect()+` WHERE kind='`+id.Kind+`' AND kind=$1 AND key=$2 AND aux=$3 LIMIT 1`, id.Kind, id.Key, id.Aux)
		if e != nil {
			return e
		}
		defer rows.Close()
		if !rows.Next() {
			if e = rows.Err(); e != nil {
				return e
			}
			return ErrPipelineNotFound
		}
		result, _, e = readPipelineNode(rows)
		if e != nil {
			return e
		}
		rows.Close()
		nodes := []PipelineNode{result}
		if e = enrichPipelinePolicies(ctx, tx, nodes); e != nil {
			return e
		}
		result = nodes[0]
		return nil
	})
	if err == nil {
		nodes := []PipelineNode{result}
		err = enrichHistoryProgress(ctx, db, nodes)
		result = nodes[0]
	}
	return result, err
}
func pipelineMetric(m map[string]*float64, key string, value any) {
	switch n := value.(type) {
	case float64:
		v := n
		m[key] = &v
	case int64:
		v := float64(n)
		m[key] = &v
	case int:
		v := float64(n)
		m[key] = &v
	default:
		m[key] = nil
	}
}
func buildPipelineTopology(data map[string]any, summary map[string]map[string]*float64) PipelineTopology {
	out := PipelineTopology{Stages: []PipelineNode{}, Edges: []PipelineEdge{{From: "stage:history", To: "stage:repair", Label: "Historical prefix gates independent repair"}, {From: "stage:history", To: "stage:catalog", Label: "Verified coverage feeds catalog projection"}, {From: "stage:history", To: "stage:market", Label: "Verified outputs feed venue discovery"}, {From: "stage:catalog", To: "stage:resync", Label: "Policy resync generations"}, {From: "stage:market", To: "stage:datum", Label: "Datum preimage waiting gates"}, {From: "stage:resync", To: "stage:market", Label: "Independent policy / venue streams"}}}
	labels := map[string]string{"history": "Ledger history", "repair": "Metadata repair", "catalog": "Catalog projection", "market": "Market discovery", "datum": "Datum repair", "resync": "Policy resync"}
	rows := func(key string) []any { v, _ := data[key].([]any); return v }
	first := func(key string) map[string]any {
		for _, raw := range rows(key) {
			row, _ := raw.(map[string]any)
			if row["chain"] == "cardano" {
				return row
			}
		}
		return map[string]any{}
	}
	for _, stage := range pipelineStages {
		node := PipelineNode{ID: "stage:" + stage, Kind: "stage", Label: labels[stage], State: "idle", HasChildren: true, Metrics: map[string]*float64{}, Relations: []PipelineRelation{}, Details: map[string]any{}}
		for k, v := range summary[stage] {
			node.Metrics[k] = v
		}
		switch stage {
		case "history":
			h := first("history")
			node.State = "unknown"
			if len(h) > 0 {
				node.State = "observed"
			}
			for target, source := range map[string]string{"acceptedSlot": "slot", "coveredSlot": "covered_slot", "height": "height"} {
				pipelineMetric(node.Metrics, target, h[source])
			}
			pipelineMetric(node.Metrics, "stableTargetSlot", data["stableTargetSlot"])
			pipelineMetric(node.Metrics, "lagSlots", data["historyLagSlots"])
			node.Details["tipStatus"] = data["tipStatus"]
			node.Details["tipReason"] = data["tipReason"]
			node.Details["tipObservedAt"] = data["tipObservedAt"]
		case "repair":
			r := first("repair")
			node.State = "unknown"
			if s, ok := r["state"].(string); ok {
				node.State = s
			}
			for target, source := range map[string]string{"slot": "slot", "targetSlot": "target_slot", "height": "height", "targetHeight": "target_height"} {
				pipelineMetric(node.Metrics, target, r[source])
			}
		case "catalog", "market":
			for _, metric := range []string{"ready", "leased", "delayed", "exhausted", "retryable", "queueParked", "dormant"} {
				zero := 0.0
				node.Metrics[metric] = &zero
			}
			for _, raw := range rows("queues") {
				q, _ := raw.(map[string]any)
				name, _ := q["queue"].(string)
				match := stage == "market" && strings.HasPrefix(name, "market-indexer") || stage == "catalog" && (name == "chain-indexer-policy" || name == "chain-indexer-asset")
				if !match {
					continue
				}
				for target, source := range map[string]string{"ready": "ready", "leased": "leased", "delayed": "delayed", "exhausted": "exhausted", "retryable": "retryableFailures", "queueParked": "parkedFailures", "dormant": "dormant"} {
					v, _ := q[source].(float64)
					*node.Metrics[target] += v
				}
			}
			if stage == "catalog" {
				if count := node.Metrics["policies"]; count != nil && *count > 0 {
					node.State = "incomplete"
					if incomplete := node.Metrics["incomplete"]; incomplete != nil && *incomplete == 0 {
						node.State = "complete"
					}
				}
			} else if count := node.Metrics["venues"]; count != nil && *count > 0 {
				node.State = "observed"
				for _, key := range []string{"ready", "leased", "delayed", "exhausted", "retryable", "queueParked"} {
					if count := node.Metrics[key]; count != nil && *count > 0 {
						node.State = "pending"
						break
					}
				}
			}
		case "datum":
			if count := node.Metrics["acceptedUnavailable"]; count != nil && *count > 0 {
				node.State = "dormant"
			}
			if count := node.Metrics["waitingJobs"]; count != nil && *count > 0 {
				node.State = "waiting"
			}
		case "resync":
			if count := node.Metrics["targets"]; count != nil && *count > 0 {
				node.State = "incomplete"
				if incomplete := node.Metrics["incomplete"]; incomplete != nil && *incomplete == 0 {
					node.State = "complete"
				}
			}
		}
		out.Stages = append(out.Stages, node)
	}
	return out
}
func readPipelineSummary(ctx context.Context, tx pgx.Tx) (map[string]map[string]*float64, error) {
	rows, err := tx.Query(ctx, `SELECT stage,metrics FROM console_observe.pipeline_stage_summary`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[string]*float64{}
	for rows.Next() {
		var stage string
		var raw []byte
		if err = rows.Scan(&stage, &raw); err != nil {
			return nil, err
		}
		var m map[string]*float64
		if err = json.Unmarshal(raw, &m); err != nil {
			return nil, fmt.Errorf("invalid pipeline summary: %w", err)
		}
		out[stage] = m
	}
	return out, rows.Err()
}
