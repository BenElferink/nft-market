package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestCollectorObservesAdmissionWithoutOpeningProviderConnection(t *testing.T) {
	db := adminIntegrationDB(t)
	var requests atomic.Int32
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1); w.WriteHeader(500) }))
	defer endpoint.Close()
	t.Setenv("OGMIOS_URL", endpoint.URL)
	data, status, _, err := collectPipeline(context.Background(), db)
	if err != nil || status != "partial" || requests.Load() != 0 {
		t.Fatal("read-only collector opened an unadmitted provider connection", status, requests.Load(), err)
	}
	if data["tipStatus"] != "unavailable" || data["tipSlot"] != nil || data["tipObservedAt"] != nil || data["tipReason"] == "" {
		t.Fatal("collector retained or invented live tip evidence", data)
	}
	stamp, _ := data["tipUnavailableAt"].(string)
	if _, err = time.Parse(time.RFC3339Nano, stamp); err != nil {
		t.Fatal("tip unavailability missing observation time", stamp, err)
	}
	if data["providerAdmissionStatus"] != "ok" {
		t.Fatal("redacted SQL admission evidence unavailable", data)
	}
}
