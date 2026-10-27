package releaserehearsal

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/coder/websocket"
)

type fixturePeer struct {
	active            atomic.Int64
	peak              atomic.Int64
	armed             atomic.Bool
	everArmed         atomic.Bool
	occupied          atomic.Bool
	gatePermitted     atomic.Bool
	everGated         atomic.Bool
	gating            atomic.Bool
	overlapRejections atomic.Int64
	injected          atomic.Int64
	rejected          atomic.Int64
	mu                sync.Mutex
	sockets           map[*websocket.Conn]struct{}
}

type rpcRequest struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

func newPeer() *fixturePeer { return &fixturePeer{sockets: map[*websocket.Conn]struct{}{}} }

func (p *fixturePeer) armOnce() bool {
	if !p.everArmed.CompareAndSwap(false, true) {
		return false
	}
	p.armed.Store(true)
	return true
}

func (p *fixturePeer) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for socket := range p.sockets {
		socket.CloseNow()
	}
}

func (p *fixturePeer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && r.URL.Path == "/checkpoints" {
		writeJSON(w, []store.Document{{"slot_no": fixtureSlot, "header_hash": initialHash}})
		return
	}
	if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/matches/") && len(r.URL.Path) < 2048 && len(r.URL.RawQuery) < 4096 {
		writeJSON(w, []any{})
		return
	}
	if r.URL.Path != "/" || !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		http.Error(w, "fixed synthetic fixture", http.StatusNotFound)
		return
	}
	if p.armed.CompareAndSwap(true, false) {
		p.injected.Add(1)
		http.Error(w, "synthetic transport unavailable", http.StatusServiceUnavailable)
		return
	}
	// Explicitly simulate the selected upstream's one physical session. This
	// fixture limit is separate from SQL admission and is never provider proof.
	if !p.occupied.CompareAndSwap(false, true) {
		p.overlapRejections.Add(1)
		http.Error(w, "synthetic session occupied", http.StatusTooManyRequests)
		return
	}
	defer p.occupied.Store(false)
	socket, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: []string{providerAddress}})
	if err != nil {
		return
	}
	socket.SetReadLimit(16 << 10)
	p.mu.Lock()
	p.sockets[socket] = struct{}{}
	p.mu.Unlock()
	current := p.active.Add(1)
	for previous := p.peak.Load(); current > previous && !p.peak.CompareAndSwap(previous, current); previous = p.peak.Load() {
	}
	defer func() { p.active.Add(-1); p.mu.Lock(); delete(p.sockets, socket); p.mu.Unlock(); socket.CloseNow() }()
	point := fixtureSlot
	for requests := 0; requests < 256; requests++ {
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		_, raw, err := socket.Read(ctx)
		cancel()
		if err != nil {
			return
		}
		var request rpcRequest
		if len(raw) > 16<<10 || json.Unmarshal(raw, &request) != nil || len(request.ID) == 0 || len(request.ID) > 128 {
			return
		}
		// A history pull closes before committing its checkpoint. Once the
		// controller has separately observed a ready worker and committed mint,
		// hold one NEW turn long enough to journal and SIGKILL that real process.
		// The four-second synthetic response latency stays inside its native
		// eight-second provider turn; no SQL lease/deadline is changed.
		if p.shouldGate(requests) {
			p.gating.Store(true)
			timer := time.NewTimer(4 * time.Second)
			select {
			case <-r.Context().Done():
				timer.Stop()
			case <-timer.C:
			}
			p.gating.Store(false)
		}
		answer, ok := rpcAnswer(request, &point)
		if !ok {
			p.rejected.Add(1)
			return
		}
		response, err := json.Marshal(store.Document{"jsonrpc": "2.0", "id": request.ID, "result": answer})
		if err != nil {
			return
		}
		ctx, cancel = context.WithTimeout(r.Context(), 2*time.Second)
		err = socket.Write(ctx, websocket.MessageText, response)
		cancel()
		if err != nil {
			return
		}
	}
}

func (p *fixturePeer) shouldGate(requestIndex int) bool {
	return requestIndex == 0 && p.gatePermitted.Load() && p.everGated.CompareAndSwap(false, true)
}

func rpcAnswer(request rpcRequest, point *int64) (any, bool) {
	switch request.Method {
	case "queryNetwork/genesisConfiguration":
		return store.Document{"networkMagic": 764824073}, true
	case "queryNetwork/tip":
		return store.Document{"slot": fixtureSlot + 5000, "id": strings.Repeat("f", 64)}, true
	case "findIntersection":
		var params struct {
			Points []struct {
				Slot int64  `json:"slot"`
				Hash string `json:"id"`
			} `json:"points"`
		}
		if json.Unmarshal(request.Params, &params) != nil || len(params.Points) != 1 {
			return nil, false
		}
		candidate := params.Points[0]
		if !((candidate.Slot == fixtureSlot && candidate.Hash == initialHash) || (candidate.Slot == fixtureSlot+1 && candidate.Hash == mintedHash)) {
			return nil, false
		}
		*point = candidate.Slot
		return store.Document{"intersection": store.Document{"slot": candidate.Slot, "id": candidate.Hash}, "tip": store.Document{"slot": fixtureSlot + 5000, "id": strings.Repeat("f", 64)}}, true
	case "nextBlock":
		height, slot, hash, ancestor := int64(3), fixtureSlot+5000, strings.Repeat("d", 64), mintedHash
		transactions := []any{}
		if *point == fixtureSlot {
			height, slot, hash, ancestor = 2, fixtureSlot+1, mintedHash, initialHash
			transactions = append(transactions, store.Document{"id": fixtureTx, "spends": "inputs", "inputs": []any{}, "outputs": []any{}, "mint": store.Document{mintPolicy: store.Document{"01": "1"}}})
		}
		*point = slot
		return store.Document{"direction": "forward", "block": store.Document{"height": height, "slot": slot, "id": hash, "ancestor": ancestor, "transactions": transactions}, "tip": store.Document{"slot": fixtureSlot + 5000, "id": strings.Repeat("f", 64)}}, true
	}
	// Deliberately no transaction submission, signing, arbitrary method proxy,
	// protocol-parameter fiction or externally hosted endpoint fallback.
	return nil, false
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(value)
}

func boundedJSON(r io.Reader, limit int64, value any) error {
	body, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil || int64(len(body)) > limit {
		return io.ErrShortBuffer
	}
	return json.Unmarshal(body, value)
}
