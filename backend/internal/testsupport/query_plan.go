package testsupport

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// PlanVisits executes sql inside a rolled-back transaction, prepared as pgx
// prepares it. It reports the rows that scans of relation read (returned and
// filtered, over all loops) plus the entries of every bitmap index scan, which
// names no relation, and how many scan nodes read relation. Row counts, unlike
// node names or timings, state the bound that a query-plan regression breaks.
func PlanVisits(t testing.TB, conn *pgx.Conn, relation, mode, sql string, args ...any) (rows float64, scans int) {
	t.Helper()
	ctx := context.Background()
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
		// Prepared statements are session state and survive the rollback.
		_, _ = conn.Exec(ctx, "DEALLOCATE plan_visits")
	}()
	literals := make([]string, len(args))
	for i, arg := range args {
		switch v := arg.(type) {
		case string:
			literals[i] = "'" + strings.ReplaceAll(v, "'", "''") + "'"
		case int, int64, bool:
			literals[i] = fmt.Sprint(v)
		default:
			t.Fatalf("unsupported plan argument %T", arg)
		}
	}
	if _, err = tx.Exec(ctx, "SET LOCAL plan_cache_mode="+mode); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, "PREPARE plan_visits AS "+sql); err != nil {
		t.Fatal(err)
	}
	execute := "EXECUTE plan_visits"
	if len(args) > 0 {
		execute += "(" + strings.Join(literals, ",") + ")"
	}
	var raw []byte
	if err = tx.QueryRow(ctx, "EXPLAIN (ANALYZE, TIMING OFF, FORMAT JSON) "+execute, pgx.QueryExecModeSimpleProtocol).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var plans []struct{ Plan map[string]any }
	if err = json.Unmarshal(raw, &plans); err != nil || len(plans) != 1 {
		t.Fatal("unreadable plan", err)
	}
	var walk func(map[string]any)
	walk = func(node map[string]any) {
		number := func(key string) float64 {
			v, _ := node[key].(float64)
			return v
		}
		if node["Relation Name"] == relation && node["Node Type"] != "ModifyTable" {
			scans++
			rows += (number("Actual Rows") + number("Rows Removed by Filter") + number("Rows Removed by Index Recheck")) * number("Actual Loops")
		}
		if node["Node Type"] == "Bitmap Index Scan" {
			rows += number("Actual Rows") * number("Actual Loops")
		}
		children, _ := node["Plans"].([]any)
		for _, child := range children {
			if plan, ok := child.(map[string]any); ok {
				walk(plan)
			}
		}
	}
	walk(plans[0].Plan)
	return rows, scans
}
