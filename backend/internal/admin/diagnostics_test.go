package admin

import "testing"

func TestDiagnosticPayloadBounds(t *testing.T) {
	activity := map[string]any{"sessions": []any{}, "locks": []any{}, "blockingEdges": []any{}}
	if err := validateDatabaseDiagnostics(activity, true); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"sessions", "locks", "blockingEdges"} {
		original := activity[key]
		activity[key] = make([]any, 101)
		if validateDatabaseDiagnostics(activity, true) == nil {
			t.Fatalf("unbounded %s accepted", key)
		}
		activity[key] = original
	}
	if validateDatabaseDiagnostics(nil, false) == nil {
		t.Fatal("null diagnostic accepted")
	}
	full := map[string]any{"tables": []any{}, "storage": map[string]any{"tables": []any{}, "indexes": []any{}, "topRelations": []any{}}, "maintenance": map[string]any{"tables": []any{}, "vacuumProgress": []any{}, "analyzeProgress": []any{}}, "durability": map[string]any{"replication": []any{}, "replicationSlots": []any{}}}
	if err := validateDatabaseDiagnostics(full, false); err != nil {
		t.Fatal(err)
	}
	storage := full["storage"].(map[string]any)
	storage["topRelations"] = make([]any, 21)
	if validateDatabaseDiagnostics(full, false) == nil {
		t.Fatal("unbounded top relations accepted")
	}
	storage["topRelations"] = []any{}
	storage["indexes"] = nil
	if validateDatabaseDiagnostics(full, false) == nil {
		t.Fatal("missing diagnostic array accepted")
	}
}
