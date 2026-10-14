package api

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"
)

func TestAnonymousAdmissionIsBoundedWithoutDatabase(t *testing.T) {
	s := Server{}
	now := time.Unix(600, 0)
	s.admission.now = func() time.Time { return now }
	for i := 0; i < podMinuteBudget; i++ {
		ok, err := s.allow(request(fmt.Sprintf("192.0.2.%d:1234", i%250), "GET /home"), podMinuteBudget)
		if !ok || err != nil {
			t.Fatalf("public request %d denied: %v", i, err)
		}
	}
	if ok, err := s.allow(request("198.51.100.1:1", "GET /other"), podMinuteBudget); ok || err != nil {
		t.Fatalf("global budget bypassed: %v %v", ok, err)
	}
	if len(s.admission.hits) > maxAdmissionKeys {
		t.Fatal("unbounded limiter memory")
	}
	now = now.Add(time.Minute)
	if ok, err := s.allow(request("198.51.100.1:2", "GET /home"), 1); !ok || err != nil {
		t.Fatalf("expired admission did not reset: %v", err)
	}
	if len(s.admission.hits) != 1 {
		t.Fatal("expired identities were retained")
	}
	// No database is installed: rejection must happen before a durable write.
	r := request("198.51.100.1:3", "GET /home")
	r.Method = http.MethodPost
	if ok, err := s.allow(r, 1); ok || err != nil {
		t.Fatalf("rejected request accessed database: %v %v", ok, err)
	}
}

func TestWriteBudgetRemainsDurableAcrossReplicas(t *testing.T) {
	db := integrationDB(t)
	one, two := Server{DB: db}, Server{DB: db}
	accepted := 0
	for _, server := range []*Server{&one, &two} {
		for i := 0; i < 4; i++ {
			r := request("192.0.2.1:3", "PUT /collections/{chain}/{policy}")
			r.Method = "PUT"
			ok, err := server.allow(r, 4)
			if err != nil {
				t.Fatal(err)
			}
			if ok {
				accepted++
			}
		}
	}
	var hits int
	if err := db.Pool.QueryRow(context.Background(), `SELECT hits FROM request_rate_limits`).Scan(&hits); err != nil {
		t.Fatal(err)
	}
	if accepted != 4 || hits != 8 {
		t.Fatalf("write budget per replica: accepted=%d durable=%d", accepted, hits)
	}
}

func TestReadSaturationCannotConsumeWriteReserve(t *testing.T) {
	a := admission{}
	for i := 0; i < podMinuteBudget; i++ {
		if !a.allow("read", podMinuteBudget, false) {
			t.Fatal("read budget smaller than configured")
		}
	}
	if a.allow("other-reader", 1, false) {
		t.Fatal("read saturation bypassed")
	}
	for i := 0; i < podWriteBudget; i++ {
		if !a.allow("signed", podWriteBudget, true) {
			t.Fatalf("read flood stole write slot %d", i)
		}
	}
	if a.allow("other-write", 1, true) {
		t.Fatal("write budget bypassed")
	}
}
