package config

import "testing"

func TestWorkerDatabasePoolLimit(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want int32
	}{{"", 4}, {"2", 2}, {"3", 3}, {"4", 4}, {"1", 0}, {"5", 0}, {"-1", 0}, {"bad", 0}} {
		t.Run(tc.raw, func(t *testing.T) {
			t.Setenv("WORKER_DATABASE_MAX_CONNECTIONS", tc.raw)
			got, err := WorkerDatabasePoolLimit()
			if got != tc.want || (err != nil) != (tc.want == 0) {
				t.Fatalf("limit=%d error=%v", got, err)
			}
		})
	}
}

func TestDatabasePoolRejectsInvalidBounds(t *testing.T) {
	for _, n := range []int32{-1, 9} {
		if _, err := (Config{Runtime: DatabaseRuntime{Workload: "worker"}, DatabaseMaxConnections: n}).DatabasePoolLimit(); err == nil {
			t.Fatalf("accepted %d", n)
		}
	}
	if got, err := (Config{Runtime: DatabaseRuntime{Workload: "worker"}}).DatabasePoolLimit(); err != nil || got != 4 {
		t.Fatalf("default %d %v", got, err)
	}
}
