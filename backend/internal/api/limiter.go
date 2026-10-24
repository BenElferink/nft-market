package api

import (
	"net/http"
	"sync"
	"time"
)

// Admission is bounded in both memory and work. In particular, a rejected
// anonymous request must never contend on a PostgreSQL row or use the pool.
const maxAdmissionKeys = 8192
const podMinuteBudget = 6000
const podWriteBudget = 120

type admission struct {
	mu           sync.Mutex
	window       int64
	total        int
	writes       int
	cleanupAfter time.Time
	hits         map[string]int
	now          func() time.Time
}

func (a *admission) allow(key string, limit int, write bool) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	if a.now != nil {
		now = a.now()
	}
	window := now.Unix() / 60
	if a.hits == nil || a.window != window {
		a.window, a.total, a.hits = window, 0, make(map[string]int)
		a.writes = 0
	}
	if (!write && a.total >= podMinuteBudget) || a.hits[key] >= limit || (write && a.writes >= podWriteBudget) {
		return false
	}
	if _, exists := a.hits[key]; !exists && len(a.hits) >= maxAdmissionKeys {
		return false
	}
	if write {
		a.writes++
	} else {
		a.total++
	}
	a.hits[key]++
	return true
}

func (a *admission) cleanupDue() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	if now.Before(a.cleanupAfter) {
		return false
	}
	a.cleanupAfter = now.Add(time.Minute)
	return true
}

func durableLimit(r *http.Request) bool {
	if r.Method == http.MethodPost && (r.URL.Path == "/assets/batch" || r.URL.Path == "/collections/batch") {
		return false
	}
	return r.Method != http.MethodGet && r.Method != http.MethodHead
}
