package media

import (
	"container/list"
	"context"
	"crypto/sha256"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	// ipfsDeadTTL is how long a CID/path that timed out or answered 502/504 is
	// answered with an immediate no-store 502 without contacting the upstream.
	ipfsDeadTTL = 60 * time.Second
	// ipfsDeadMax bounds the negative cache; the oldest entry is evicted first.
	ipfsDeadMax = 4096
	// ipfsPerCIDFetches bounds concurrent upstream fetches (until the first
	// body chunk) per root CID.
	ipfsPerCIDFetches = 1
)

// ipfsLimits keeps the per-CID gate and the negative cache.
// The zero value is ready. All maps are bounded: gates exist only while a
// request holds or awaits them (at most the 80 admitted requests) and the
// negative cache holds at most ipfsDeadMax fixed-size keys.
type ipfsLimits struct {
	mu    sync.Mutex
	cids  map[string]*ipfsGate
	dead  map[[sha256.Size]byte]*list.Element
	order list.List // *ipfsDead, oldest (earliest expiry) first
}

type ipfsGate struct {
	sem  chan struct{}
	refs int // holders plus waiters
}

type ipfsDead struct {
	key     [sha256.Size]byte
	expires time.Time
}

// acquire takes one permit of the gate named key, waiting until the request's
// context ends. Callers wait before holding any shared upstream slot.
func (l *ipfsLimits) acquire(ctx context.Context, key string, size int) (release func(), ok bool) {
	l.mu.Lock()
	if l.cids == nil {
		l.cids = map[string]*ipfsGate{}
	}
	g := l.cids[key]
	if g == nil {
		g = &ipfsGate{sem: make(chan struct{}, size)}
		l.cids[key] = g
	}
	g.refs++
	l.mu.Unlock()
	leave := func() {
		l.mu.Lock()
		if g.refs--; g.refs == 0 {
			delete(l.cids, key)
		}
		l.mu.Unlock()
	}
	select {
	case g.sem <- struct{}{}:
		return func() { <-g.sem; leave() }, true
	case <-ctx.Done():
		leave()
		return nil, false
	}
}

func ipfsDeadKey(content string) [sha256.Size]byte { return sha256.Sum256([]byte(content)) }

// isDead reports whether the key is negatively cached at now.
func (l *ipfsLimits) isDead(key [sha256.Size]byte, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.dead[key]
	if !ok {
		return false
	}
	if now.Before(e.Value.(*ipfsDead).expires) {
		return true
	}
	l.order.Remove(e)
	delete(l.dead, key)
	return false
}

// markDead negatively caches the key until now+ipfsDeadTTL, dropping expired
// entries first and then the oldest ones beyond ipfsDeadMax.
func (l *ipfsLimits) markDead(key [sha256.Size]byte, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.dead == nil {
		l.dead = map[[sha256.Size]byte]*list.Element{}
	}
	if e, ok := l.dead[key]; ok {
		l.order.Remove(e)
		delete(l.dead, key)
	}
	for e := l.order.Front(); e != nil && !now.Before(e.Value.(*ipfsDead).expires); e = l.order.Front() {
		delete(l.dead, e.Value.(*ipfsDead).key)
		l.order.Remove(e)
	}
	for l.order.Len() >= ipfsDeadMax {
		e := l.order.Front()
		delete(l.dead, e.Value.(*ipfsDead).key)
		l.order.Remove(e)
	}
	l.dead[key] = l.order.PushBack(&ipfsDead{key: key, expires: now.Add(ipfsDeadTTL)})
}

func (l *ipfsLimits) deadLen() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.dead)
}

// ipfsContentID splits the validated content into its root CID and the
// path-qualified negative-cache identity (the filename query is excluded).
func ipfsContentID(content string) (cid, ident string) {
	ident, _, _ = strings.Cut(content, "?")
	cid, _, _ = strings.Cut(ident, "/")
	return cid, ident
}

func (p *IPFSProxy) clock() time.Time {
	if p.now != nil {
		return p.now()
	}
	return time.Now()
}

// deadFetch reports an upstream outcome that says this CID is unreachable:
// a timeout, or an upstream 502/504. Client cancellations never qualify.
func deadFetch(r *http.Request, res upstreamResult, err error) bool {
	if err == nil || r.Context().Err() != nil {
		return false
	}
	if err == errUpstreamTimeout {
		return true
	}
	return res.upstreamFailureKind == "status" && (res.upstreamStatus == http.StatusBadGateway || res.upstreamStatus == http.StatusGatewayTimeout)
}
