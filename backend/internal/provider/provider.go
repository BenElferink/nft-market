// Package provider holds authenticated upstream access. Public handlers expose
// bounded typed operations, never URLs or arbitrary JSON-RPC methods.
package provider

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/coder/websocket"
)

type Client struct {
	// Remote delegates only named broker operations; generic transports are denied.
	Remote           Remote
	Admission        AdmissionStore
	Config           config.Config
	BlockfrostBudget func(context.Context) (bool, error)
	Workload         string
	usage            usageSummary
	HTTP             *http.Client
	mu               sync.Mutex
	verifiedAt       time.Time
	publicBudget     publicBudget
	lookupCache      lookupCache
	handshakeMu      sync.Mutex
	handshakeAfter   time.Time
	handshakeOnce    sync.Once
	handshakeGate    chan struct{}
}
type HTTPError struct{ Status int }

type transportError struct {
	category string
	cause    error
}

func (e transportError) Error() string { return "upstream connection failed (" + e.category + ")" }
func (e transportError) Unwrap() error { return e.cause }

func safeTransportError(ctx context.Context, err error) error {
	category := "transport"
	var dns *net.DNSError
	var certificate *tls.CertificateVerificationError
	var invalidCertificate x509.CertificateInvalidError
	var authority x509.UnknownAuthorityError
	var hostname x509.HostnameError
	var tlsRecord tls.RecordHeaderError
	var network net.Error
	var operation *net.OpError
	switch {
	case errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, context.Canceled):
		category = "canceled"
	case errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded):
		category = "timeout"
	case errors.As(err, &dns):
		category = "dns"
	case errors.As(err, &certificate) || errors.As(err, &invalidCertificate) || errors.As(err, &authority) || errors.As(err, &hostname) || errors.As(err, &tlsRecord):
		category = "tls"
	case errors.As(err, &network) && network.Timeout():
		category = "timeout"
	case errors.As(err, &operation) && operation.Op == "dial":
		category = "connect"
	}
	return transportError{category: category, cause: err}
}

var ErrResponseTooLarge = errors.New("upstream response exceeds bound")
var ErrMatchOverflow = errors.New("Kupo matches exceed bound")
var ErrDatumUnavailable = errors.New("datum is not available yet")

func (e HTTPError) Error() string { return fmt.Sprintf("upstream HTTP status %d", e.Status) }
func New(c config.Config) *Client {
	return &Client{Config: c, HTTP: &http.Client{Timeout: 40 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("upstream redirects are refused") }}}
}
func (c *Client) Request(ctx context.Context, method, endpoint, key string, body any, out any, max int64) error {
	return c.request(ctx, method, endpoint, key, body, out, max, nil)
}

func (c *Client) request(ctx context.Context, method, endpoint, key string, body any, out any, max int64, headers *http.Header) error {
	if c.Remote != nil && !remoteFiatRead(method, endpoint, key, body, max) {
		return ErrRemoteOperation
	}
	if durableRPC(body) {
		if err := c.Config.Activation.RequireLive(); err != nil {
			return err
		}
	}
	if ctx.Value(publicWorkKey{}) != nil {
		if c.publicBudget.active.Add(1) > 8 {
			c.publicBudget.active.Add(-1)
			return ErrPublicBudget
		}
		defer c.publicBudget.active.Add(-1)
	}
	var input io.Reader
	if body != nil {
		input = bytes.NewReader(store.JSON(body))
	}
	req, e := http.NewRequestWithContext(ctx, method, endpoint, input)
	if e != nil {
		return errors.New("invalid upstream request")
	}
	providerName := c.requestProvider(req.URL)
	if c.admissionRequired() && c.Admission == nil && providerName != "" {
		return ErrAdmissionUnavailable
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		header := "dmtr-api-key"
		if strings.Contains(endpoint, "blockfrost.io/") {
			header = "project_id"
		}
		req.Header.Set(header, key)
	}
	for attempt := 0; attempt < 5; attempt++ {
		if attempt > 0 && req.GetBody != nil {
			req.Body, e = req.GetBody()
			if e != nil {
				return errors.New("upstream replay failed")
			}
		}
		if err := c.publicBudget.take(ctx, strings.Contains(endpoint, ".blockfrost.io/")); err != nil {
			return err
		}
		host := strings.ToLower(req.URL.Hostname())
		paid := host == "cardano-"+c.Config.Public.Network+".blockfrost.io"
		if host == "blockfrost.io" || strings.HasSuffix(host, ".blockfrost.io") {
			if !paid || !c.BlockfrostEnabled() {
				return ErrBlockfrostDisabled
			}
			if c.BlockfrostBudget == nil {
				return ErrBlockfrostBudget
			}
			allowed, err := c.BlockfrostBudget(ctx)
			if err != nil || !allowed {
				return ErrBlockfrostBudget
			}
			// Reservation may have waited on another replica. Expiry is absolute.
			if !c.BlockfrostEnabled() {
				return ErrBlockfrostDisabled
			}
		}
		if providerName != "" {
			if _, err := c.AcquireAdmission(ctx, providerName); err != nil {
				return err
			}
		}
		started := time.Now()
		resp, e := c.HTTP.Do(req)
		c.recordUsage(req.URL, resp, e, time.Since(started))
		if e != nil {
			return safeTransportError(ctx, e)
		}
		if resp.StatusCode == 429 && providerName != "" {
			resp.Body.Close()
			if err := c.admissionCooldown(ctx, providerName, time.Second); err != nil {
				return err
			}
			return AdmissionError{RetryAfter: time.Second}
		}
		if resp.StatusCode == 429 && attempt < 4 && !paid && !durableRPC(body) {
			resp.Body.Close()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(1<<attempt) * time.Second):
			}
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			resp.Body.Close()
			return HTTPError{resp.StatusCode}
		}
		b, e := io.ReadAll(io.LimitReader(resp.Body, max+1))
		resp.Body.Close()
		if e != nil {
			return errors.New("upstream response read failed")
		}
		if int64(len(b)) > max {
			return ErrResponseTooLarge
		}
		d := json.NewDecoder(bytes.NewReader(b))
		d.UseNumber()
		if e = d.Decode(out); e != nil {
			return errors.New("invalid upstream JSON")
		}
		if d.Decode(new(any)) != io.EOF {
			return errors.New("trailing upstream JSON")
		}
		if headers != nil {
			*headers = resp.Header.Clone()
		}
		return nil
	}
	return errors.New("upstream rate limited")
}
func HTTPURL(raw string) string {
	return strings.TrimRight(strings.Replace(strings.Replace(raw, "wss://", "https://", 1), "ws://", "http://", 1), "/")
}
func WSURL(raw string) string {
	return strings.Replace(strings.Replace(HTTPURL(raw), "https://", "wss://", 1), "http://", "ws://", 1)
}
func durableRPC(body any) bool {
	switch b := body.(type) {
	case map[string]any:
		return b["method"] == "submitTransaction"
	case map[string]string:
		return b["method"] == "submitTransaction"
	}
	return false
}

func (c *Client) RPC(ctx context.Context, method string, params any, out any) error {
	if c.Remote != nil {
		return ErrRemoteOperation
	}
	if method == "submitTransaction" {
		if err := c.Config.Activation.RequireLive(); err != nil {
			return err
		}
	}
	if c.Admission != nil || c.admissionRequired() {
		session, err := c.Connect(ctx)
		if err != nil {
			// Preserve SQL queue guidance before inspecting its HTTP429 unwrap.
			var capacity AdmissionError
			if errors.As(err, &capacity) {
				return err
			}
			var status HTTPError
			if errors.As(err, &status) && status.Status == http.StatusTooManyRequests {
				return AdmissionError{RetryAfter: 30 * time.Second}
			}
			return err
		}
		defer session.Close()
		return session.CallInto(ctx, method, params, out)
	}
	if c.Config.OgmiosURL == "" {
		return errors.New("Ogmios is unavailable")
	}
	var response struct {
		Error  json.RawMessage `json:"error"`
		Result json.RawMessage `json:"result"`
	}
	if e := c.Request(ctx, "POST", HTTPURL(c.Config.OgmiosURL), c.Config.OgmiosKey, map[string]any{"jsonrpc": "2.0", "method": method, "params": params, "id": "backend"}, &response, 8000000); e != nil {
		return e
	}
	if len(response.Error) > 0 && string(response.Error) != "null" {
		return errors.New("upstream ledger query rejected")
	}
	if len(response.Result) == 0 {
		return errors.New("missing upstream result")
	}
	d := json.NewDecoder(bytes.NewReader(response.Result))
	d.UseNumber()
	return d.Decode(out)
}

type Session struct {
	lease     *AdmissionLease
	client    *Client
	release   func()
	closeOnce sync.Once
	Socket    *websocket.Conn
	mu        sync.Mutex
	id        int
}

func (c *Client) Connect(ctx context.Context) (_ *Session, resultErr error) {
	diagnostic := connectionDiagnostic{started: time.Now(), class: admissionClass(ctx)}
	defer func() { diagnostic.report(resultErr) }()
	if c.Remote != nil {
		return nil, ErrRemoteOperation
	}
	release := func() {}
	if ctx.Value(publicWorkKey{}) != nil {
		if c.publicBudget.active.Add(1) > 8 {
			c.publicBudget.active.Add(-1)
			return nil, ErrPublicBudget
		}
		release = func() { c.publicBudget.active.Add(-1) }
	}
	lease, err := c.AcquireProviderSession(ctx, "ogmios")
	if err != nil {
		release()
		return nil, err
	}
	if lease != nil {
		diagnostic.token = lease.request.Token
		previous := release
		release = func() { previous(); lease.Close() }
		ctx = lease.Context()
	}
	// Serialize upgrades, not established sessions. Every waiter must observe
	// the preceding upgrade's rejection before spending another attempt.
	unlock, err := c.lockHandshake(ctx)
	if err != nil {
		release()
		return nil, safeTransportError(ctx, err)
	}
	defer unlock()
	for {
		if err := ctx.Err(); err != nil {
			release()
			return nil, safeTransportError(ctx, err)
		}
		c.handshakeMu.Lock()
		wait := min(time.Until(c.handshakeAfter), 30*time.Second)
		c.handshakeMu.Unlock()
		if wait <= 0 {
			break
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			release()
			return nil, safeTransportError(ctx, ctx.Err())
		case <-timer.C:
		}
	}
	if err := c.publicBudget.take(ctx, false); err != nil {
		release()
		return nil, err
	}
	h := http.Header{}
	if c.Config.OgmiosKey != "" {
		h.Set("dmtr-api-key", c.Config.OgmiosKey)
	}
	// Bind before dialing: expiry must wait for the dial to finish closing,
	// even if the handshake was in flight when its context was canceled.
	var dialDone chan struct{}
	var socket *websocket.Conn
	if lease != nil {
		dialDone = make(chan struct{})
		if err := lease.beginTransport(func() error {
			select {
			case <-dialDone:
				if socket != nil {
					socket.CloseNow()
				}
				return nil
			case <-time.After(2 * time.Second):
				return ErrAdmissionUnavailable
			}
		}); err != nil {
			release()
			return nil, err
		}
	}
	diagnostic.phase = "dial"
	diagnostic.dialStarted = time.Now()
	if deadline, ok := ctx.Deadline(); ok {
		diagnostic.bounded = true
		diagnostic.remaining = time.Until(deadline)
	}
	s, response, e := websocket.Dial(ctx, WSURL(c.Config.OgmiosURL), &websocket.DialOptions{HTTPHeader: h, HTTPClient: c.HTTP})
	diagnostic.dialDuration = time.Since(diagnostic.dialStarted)
	diagnostic.cause = e
	diagnostic.upgraded = e == nil
	if response != nil {
		diagnostic.status = response.StatusCode
	}
	socket = s
	if dialDone != nil {
		close(dialDone)
	}
	if e != nil {
		defer release()
		if response != nil && response.StatusCode != http.StatusSwitchingProtocols {
			if response.StatusCode == http.StatusTooManyRequests {
				failure := lease.failed("throttled", fmt.Errorf("Ogmios connection failed: %w", ogmiosAdmissionFailure(response)))
				c.handshakeMu.Lock()
				c.handshakeAfter = time.Now().Add(30 * time.Second)
				c.handshakeMu.Unlock()
				cooldownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				if err := c.admissionCooldown(cooldownCtx, "ogmios", 30*time.Second); err != nil {
					return nil, err
				}
				return nil, failure
			}
			kind := "transport"
			if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
				kind = "auth"
			}
			return nil, lease.failed(kind, fmt.Errorf("Ogmios connection failed: %w", HTTPError{response.StatusCode}))
		}
		failure := fmt.Errorf("Ogmios connection failed: %w", safeTransportError(ctx, e))
		if lease.callerCanceled() {
			// The caller aborted its own dial before any upgrade. Release (the
			// deferred lease.Close) decides the outcome from the same state.
			return nil, errors.Join(ErrAdmissionUnavailable, failure)
		}
		return nil, lease.failed("transport", failure)
	}
	s.SetReadLimit(8000000)
	session := &Session{Socket: s, client: c, release: release, lease: lease}
	if lease != nil {
		diagnostic.phase = "ownership_check"
		if err := lease.Check(ctx); err != nil {
			session.Close()
			return nil, err
		}
		if lease.recovering {
			diagnostic.phase = "recovery_proof"
			// Prove the selected network on this candidate's own socket. Calling
			// Client.Verify/RPC here would request a second scarce connection.
			var genesis struct {
				NetworkMagic *uint32 `json:"networkMagic"`
			}
			err := session.CallInto(ctx, "queryNetwork/genesisConfiguration", map[string]any{"era": "shelley"}, &genesis)
			if err == nil && (c.Config.Public.NetworkMagic == 0 || genesis.NetworkMagic == nil || *genesis.NetworkMagic != c.Config.Public.NetworkMagic) {
				err = errors.New("provider recovery network identity mismatch")
			}
			if err != nil {
				kind := "protocol"
				if ctx.Err() != nil || isAdmissionFailure(err) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
					kind = "transport"
				}
				failure := lease.failed(kind, err)
				diagnostic.cause = err
				session.Close()
				return nil, failure
			}
			diagnostic.phase = "recovery_ready"
			if err = lease.Check(ctx); err == nil {
				err = lease.outcome("ready")
			}
			if err != nil {
				session.Close()
				return nil, err
			}
		}
		diagnostic.phase = "establish"
		if err := lease.establishedSession(); err != nil {
			session.Close()
			return nil, err
		}
	}
	return session, nil
}

func (c *Client) lockHandshake(ctx context.Context) (func(), error) {
	c.handshakeOnce.Do(func() { c.handshakeGate = make(chan struct{}, 1) })
	select {
	case c.handshakeGate <- struct{}{}:
		return func() { <-c.handshakeGate }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *Session) AdmissionDeadline() time.Time {
	if s.lease == nil {
		return time.Time{}
	}
	return s.lease.Deadline()
}

func (s *Session) Close() {
	s.closeOnce.Do(func() {
		// Responses are consumed before releasing a session. Waiting for a
		// peer's close acknowledgement only retains scarce upstream capacity;
		// it is not part of any chain or transaction proof.
		s.Socket.CloseNow()
		if s.release != nil {
			s.release()
		}
	})
}
func (s *Session) Call(ctx context.Context, method string, params any) (store.Document, error) {
	var result store.Document
	err := s.CallInto(ctx, method, params, &result)
	return result, err
}

// CallSized reports the authenticated response's encoded size for callers
// that retain several results. Transport limits still apply to each response.
func (s *Session) CallSized(ctx context.Context, method string, params any) (store.Document, int, error) {
	var result store.Document
	size, err := s.callInto(ctx, method, params, &result)
	return result, size, err
}
func (s *Session) CallInto(ctx context.Context, method string, params any, out any) error {
	_, err := s.callInto(ctx, method, params, out)
	return err
}
func (s *Session) callInto(ctx context.Context, method string, params any, out any) (int, error) {
	if method == "submitTransaction" {
		if s.client == nil {
			return 0, config.ErrMarketInactive
		}
		if err := s.client.Config.Activation.RequireLive(); err != nil {
			return 0, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client != nil {
		if err := s.client.publicBudget.take(ctx, false); err != nil {
			return 0, err
		}
	}
	if s.lease != nil {
		if err := s.lease.RecordCall(ctx); err != nil {
			return 0, err
		}
		if err := s.lease.RecordMessage(ctx); err != nil {
			return 0, err
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, s.lease.Deadline())
		defer cancel()
	}
	s.id++
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		if s.lease != nil && !time.Now().Before(s.lease.Deadline()) {
			return 0, ErrAdmissionLeaseLost
		}
		return 0, err
	}
	if e := s.Socket.Write(ctx, websocket.MessageText, store.JSON(store.Document{"jsonrpc": "2.0", "method": method, "params": params, "id": s.id})); e != nil {
		if s.lease != nil && !time.Now().Before(s.lease.Deadline()) {
			return 0, ErrAdmissionLeaseLost
		}
		return 0, errors.New("Ogmios send failed")
	}
	for {
		_, b, e := s.Socket.Read(ctx)
		if e != nil {
			if s.lease != nil && !time.Now().Before(s.lease.Deadline()) {
				return 0, ErrAdmissionLeaseLost
			}
			return 0, fmt.Errorf("Ogmios response failed: %w", safeTransportError(ctx, e))
		}
		if s.lease != nil {
			if err := s.lease.RecordMessage(ctx); err != nil {
				return 0, err
			}
		}
		var envelope struct {
			ID     int             `json:"id"`
			Error  json.RawMessage `json:"error"`
			Result json.RawMessage `json:"result"`
		}
		if e = json.Unmarshal(b, &envelope); e != nil {
			return 0, errors.New("invalid Ogmios response")
		}
		if envelope.ID != s.id {
			continue
		}
		if len(envelope.Error) > 0 && string(envelope.Error) != "null" {
			return 0, errors.New("Ogmios protocol rejected")
		}
		if len(envelope.Result) == 0 || string(envelope.Result) == "null" {
			return 0, errors.New("invalid Ogmios result")
		}
		d := json.NewDecoder(bytes.NewReader(envelope.Result))
		d.UseNumber()
		if e = d.Decode(out); e != nil {
			return 0, errors.New("invalid Ogmios result")
		}
		if method == "nextBlock" && s.lease != nil {
			if err := s.lease.RecordStreamEvent(ctx); err != nil {
				return 0, err
			}
		}
		return len(envelope.Result), nil
	}
}

type Point struct {
	Slot int64  `json:"slot_no"`
	Hash string `json:"header_hash"`
}
type Match struct {
	TxHash  string `json:"transaction_id"`
	Index   uint32 `json:"output_index"`
	Address string `json:"address"`
	Value   struct {
		Coins  json.Number            `json:"coins"`
		Assets map[string]json.Number `json:"assets"`
	} `json:"value"`
	DatumHash  string      `json:"datum_hash"`
	Datum      any         `json:"datum"`
	DatumType  string      `json:"datum_type"`
	ScriptHash string      `json:"script_hash"`
	Created    *Point      `json:"created_at"`
	Spent      *MatchSpend `json:"spent_at"`
}

type MatchSpend struct {
	Point
	TxHash     string  `json:"transaction_id"`
	InputIndex *uint32 `json:"input_index"`
	Redeemer   string  `json:"redeemer"`
}

func (m Match) UTxO() cardano.UTxO {
	u := cardano.UTxO{Ref: cardano.Ref{TxHash: m.TxHash, Index: m.Index}, Address: m.Address, Lovelace: string(m.Value.Coins), Assets: []cardano.Asset{}, DatumHash: m.DatumHash, Datum: m.Datum, DatumType: m.DatumType}
	for k, v := range m.Value.Assets {
		u.Assets = append(u.Assets, cardano.Asset{Unit: strings.ReplaceAll(k, ".", ""), Quantity: string(v)})
	}
	if m.Created != nil {
		u.CreatedSlot = m.Created.Slot
	}
	if m.Spent != nil {
		u.SpentSlot = m.Spent.Slot
		u.SpentTx = m.Spent.TxHash
	}
	return u
}
func (c *Client) Matches(ctx context.Context, pattern string, query url.Values) ([]Match, error) {
	if c.Remote != nil {
		if len(query) != 0 || !strings.HasPrefix(pattern, "*@") || !cardano.Hash.MatchString(strings.TrimPrefix(pattern, "*@")) {
			return nil, ErrRemoteOperation
		}
		return c.Remote.TransactionMatches(ctx, strings.TrimPrefix(pattern, "*@"))
	}
	return c.matches(ctx, pattern, query, nil)
}

func (c *Client) matches(ctx context.Context, pattern string, query url.Values, headers *http.Header) ([]Match, error) {
	if c.Config.KupoURL == "" {
		return nil, errors.New("Kupo is unavailable")
	}
	rows := []Match{}
	e := c.request(ctx, "GET", HTTPURL(c.Config.KupoURL)+"/matches/"+url.PathEscape(pattern)+"?"+query.Encode(), c.Config.KupoKey, nil, &rows, 8000000, headers)
	if errors.Is(e, ErrResponseTooLarge) {
		return nil, ErrMatchOverflow
	}
	if e != nil {
		return nil, e
	}
	if rows == nil {
		return nil, errors.New("Kupo matches must be an array")
	}
	if len(rows) > 20000 {
		return nil, ErrMatchOverflow
	}
	for _, m := range rows {
		if !cardano.Hash.MatchString(m.TxHash) || m.Index > 65535 || !cardano.Decimal.MatchString(string(m.Value.Coins)) {
			return nil, errors.New("invalid Kupo output")
		}
		for unit, n := range m.Value.Assets {
			if !cardano.Unit.MatchString(strings.ReplaceAll(unit, ".", "")) || !cardano.Decimal.MatchString(string(n)) {
				return nil, errors.New("invalid Kupo value")
			}
		}
	}
	return rows, nil
}
func (c *Client) Tip(ctx context.Context) (int64, error) {
	if c.Remote != nil {
		return c.Remote.Tip(ctx)
	}
	var tip store.Document
	if e := c.RPC(ctx, "queryNetwork/tip", map[string]any{}, &tip); e != nil {
		return 0, e
	}
	slot := store.Number(tip, "slot")
	if slot <= 0 {
		return 0, errors.New("chain tip unavailable")
	}
	return slot, nil
}
func (c *Client) Verify(ctx context.Context, proofAddresses []string) error {
	if c.Remote != nil {
		return c.Remote.Verify(ctx, proofAddresses)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Since(c.verifiedAt) < 5*time.Minute {
		return nil
	}
	var genesis store.Document
	if e := c.RPC(ctx, "queryNetwork/genesisConfiguration", map[string]any{"era": "shelley"}, &genesis); e != nil {
		return e
	}
	if store.Number(genesis, "networkMagic") != int64(c.Config.Public.NetworkMagic) {
		return errors.New("provider network magic mismatch")
	}
	points := []Point{}
	e := c.Request(ctx, "GET", HTTPURL(c.Config.KupoURL)+"/checkpoints", c.Config.KupoKey, nil, &points, 128000)
	if e != nil || len(points) == 0 {
		var he HTTPError
		if e != nil && (!errors.As(e, &he) || he.Status != 404) {
			return fmt.Errorf("Kupo checkpoint identity proof unavailable: %w", e)
		}
		tip, e := c.Tip(ctx)
		if e != nil {
			return e
		}
		end := tip - 2160
		if end <= 0 {
			return errors.New("provider has no stable chain point")
		}
		failures := []string{}
		attempts := 0
		for _, address := range proofAddresses[:min(3, len(proofAddresses))] {
			probes := []url.Values{
				{"created_after": {strconv.FormatInt(max(1, end-10000), 10)}, "created_before": {strconv.FormatInt(end, 10)}},
				// Quiet venues can retain live outputs created before the recent
				// window. Limit this fallback to the known address's unspent set,
				// stable upper slot, 8MB/20k rows and the caller's deadline.
				{"unspent": {""}, "created_after": {"1"}, "created_before": {strconv.FormatInt(end, 10)}, "order": {"most_recent_first"}},
			}
			for probe, query := range probes {
				attempts++
				var headers http.Header
				rows, e := c.matches(ctx, address, query, &headers)
				if e != nil {
					var transport transportError
					var httpError HTTPError
					reason := "invalid-response"
					if errors.As(e, &transport) {
						reason = transport.category
					} else if errors.As(e, &httpError) {
						reason = fmt.Sprintf("HTTP-%d", httpError.Status)
					} else if errors.Is(e, ErrMatchOverflow) {
						reason = "overflow"
					}
					operation := "recent"
					if probe == 1 {
						operation = "unspent"
					}
					failures = append(failures, operation+":"+reason)
					continue
				}
				// Standard Kupo match responses identify their indexed checkpoint in
				// paired slot/ETag headers, even when this venue had no recent output.
				// This is only a candidate: the Ogmios intersection below authenticates it.
				if point, ok := matchCheckpoint(headers); ok && point.Slot <= tip {
					points = append(points, point)
					break
				}
				for _, m := range rows {
					if m.Created != nil && m.Created.Slot >= 1 && m.Created.Slot <= end && cardano.Hash.MatchString(m.Created.Hash) {
						points = append(points, *m.Created)
						break
					}
				}
				if len(points) > 0 {
					break
				}
			}
			if len(points) > 0 {
				break
			}
		}
		if len(points) == 0 {
			return fmt.Errorf("Kupo bounded venue identity proof unavailable: %d/%d failed queries (%s)", len(failures), attempts, strings.Join(failures, ","))
		}
	}
	if len(points) == 0 || points[0].Slot <= 0 || !cardano.Hash.MatchString(points[0].Hash) {
		return errors.New("Kupo identity proof unavailable; retry after provider synchronization")
	}
	s, e := c.connectIdentity(ctx)
	if e != nil {
		return e
	}
	defer s.Close()
	r, e := s.Call(ctx, "findIntersection", map[string]any{"points": []any{map[string]any{"slot": points[0].Slot, "id": points[0].Hash}}})
	if e != nil {
		return e
	}
	p, ok := r["intersection"].(map[string]any)
	if !ok || store.Number(p, "slot") != points[0].Slot || store.String(p, "id") != points[0].Hash {
		return errors.New("Kupo does not intersect the configured network")
	}
	c.verifiedAt = time.Now()
	return nil
}

// Internal startup/operator checks can wait through transient provider admission
// pressure. Connect enforces the shared 30-second cooldown before each retry;
// public requests retain their existing single-attempt, bounded work behavior.
// Only an HTTP429 upgrade is retried, never a failed chain identity proof.
func (c *Client) connectIdentity(ctx context.Context) (*Session, error) {
	attempts := 3
	if ctx.Value(publicWorkKey{}) != nil {
		attempts = 1
	}
	for attempt := 1; ; attempt++ {
		s, err := c.Connect(ctx)
		var status HTTPError
		if !errors.As(err, &status) || status.Status != http.StatusTooManyRequests || attempt == attempts {
			return s, err
		}
	}
}
func (c *Client) UTxOs(ctx context.Context, pattern string, unit string) ([]cardano.UTxO, error) {
	if c.Remote != nil {
		return c.Remote.UTxOs(ctx, pattern, unit)
	}
	return c.utxos(ctx, pattern, unit, true)
}

// RawUTxOs is for holdings/catalog inspection that needs values, not script or
// datum preimages. It avoids one provider request per rich output.
func (c *Client) RawUTxOs(ctx context.Context, pattern string, unit string) ([]cardano.UTxO, error) {
	if c.Remote != nil {
		return c.Remote.RawUTxOs(ctx, pattern, unit)
	}
	return c.utxos(ctx, pattern, unit, false)
}
func (c *Client) utxos(ctx context.Context, pattern, unit string, hydrate bool) ([]cardano.UTxO, error) {
	q := url.Values{"unspent": {""}}
	rows, e := c.Matches(ctx, pattern, q)
	if e != nil {
		return nil, e
	}
	out := []cardano.UTxO{}
	for _, m := range rows {
		if m.Spent != nil {
			continue
		}
		u := m.UTxO()
		if unit != "" && u.Quantity(unit).Sign() <= 0 {
			continue
		}
		if hydrate && u.DatumHash != "" && u.Datum == nil && u.DatumType == "inline" {
			d, e := c.Datum(ctx, u.DatumHash)
			if e != nil {
				return nil, e
			}
			u.Datum = d
		}
		if hydrate && m.ScriptHash != "" {
			script, e := c.Script(ctx, m.ScriptHash)
			if e != nil {
				return nil, e
			}
			u.ReferenceScript = script
		}
		out = append(out, u)
	}
	return out, nil
}
func (c *Client) ByRef(ctx context.Context, refs []cardano.Ref) ([]cardano.UTxO, error) {
	if c.Remote != nil {
		return c.Remote.ByRef(ctx, refs)
	}
	if len(refs) > 200 {
		return nil, errors.New("too many output references")
	}
	out := []cardano.UTxO{}
	for _, r := range refs {
		if !cardano.Hash.MatchString(r.TxHash) || r.Index > 65535 {
			return nil, errors.New("invalid output reference")
		}
		rows, e := c.UTxOs(ctx, fmt.Sprintf("%d@%s", r.Index, r.TxHash), "")
		if e != nil {
			return nil, e
		}
		for _, u := range rows {
			if u.Ref == r {
				out = append(out, u)
			}
		}
	}
	return out, nil
}
func (c *Client) ByUnit(ctx context.Context, unit string) ([]cardano.UTxO, error) {
	if c.Remote != nil {
		return c.Remote.ByUnit(ctx, unit)
	}
	if !cardano.Unit.MatchString(unit) {
		return nil, errors.New("invalid native asset unit")
	}
	return c.UTxOs(ctx, unit[:56]+"."+unit[56:], unit)
}

// RawByUnit resolves values and addresses without loading unrelated datum or
// reference-script bytes. Callers that interpret a known script load its datum
// explicitly; transaction construction continues to use hydrated ByUnit.
func (c *Client) RawByUnit(ctx context.Context, unit string) ([]cardano.UTxO, error) {
	if c.Remote != nil {
		return c.Remote.RawByUnit(ctx, unit)
	}
	if !cardano.Unit.MatchString(unit) {
		return nil, errors.New("invalid native asset unit")
	}
	return c.RawUTxOs(ctx, unit[:56]+"."+unit[56:], unit)
}
func (c *Client) Datum(ctx context.Context, hash string) (string, error) {
	if c.Remote != nil {
		return c.Remote.Datum(ctx, hash)
	}
	hash = strings.ToLower(hash)
	value, err := c.lookupCache.get(ctx, "datum:"+hash, func() (any, int, error) { value, err := c.datum(ctx, hash); return value, len(value), err })
	if err != nil {
		return "", err
	}
	return value.(string), nil
}
func (c *Client) datum(ctx context.Context, hash string) (string, error) {
	if !cardano.Hash.MatchString(hash) {
		return "", errors.New("invalid datum hash")
	}
	return c.resolveDatum(ctx, hash)
}

func (c *Client) Blockfrost(ctx context.Context, path string, out any) error {
	if !c.BlockfrostEnabled() {
		return ErrBlockfrostDisabled
	}
	return c.Request(ctx, "GET", "https://cardano-"+c.Config.Public.Network+".blockfrost.io/api/v0"+path, c.Config.BlockfrostKey, nil, out, 8000000)
}
func (c *Client) Script(ctx context.Context, hash string) (*cardano.Script, error) {
	if c.Remote != nil {
		return c.Remote.Script(ctx, hash)
	}
	value, err := c.lookupCache.get(ctx, "script:"+hash, func() (any, int, error) {
		value, err := c.script(ctx, hash)
		if err != nil {
			return nil, 0, err
		}
		return value, len(value.CBOR), nil
	})
	if err != nil {
		return nil, err
	}
	copy := *value.(*cardano.Script)
	return &copy, nil
}
func (c *Client) script(ctx context.Context, hash string) (*cardano.Script, error) {
	if !cardano.Policy.MatchString(hash) {
		return nil, errors.New("invalid script hash")
	}
	var kupo struct {
		Language string `json:"language"`
		Script   string `json:"script"`
	}
	if e := c.Request(ctx, "GET", HTTPURL(c.Config.KupoURL)+"/scripts/"+hash, c.Config.KupoKey, nil, &kupo, 200000); e == nil {
		s := &cardano.Script{CBOR: kupo.Script, Language: map[string]string{"native": "Native", "plutus:v1": "PlutusV1", "plutus:v2": "PlutusV2", "plutus:v3": "PlutusV3"}[kupo.Language]}
		if e = cardano.VerifyScript(s, hash); e != nil {
			return nil, e
		}
		return s, nil
	} else if isAdmissionFailure(e) {
		return nil, e
	}
	var metadata struct {
		Type string `json:"type"`
	}
	var wire struct {
		CBOR string `json:"cbor"`
	}
	if e := c.Blockfrost(ctx, "/scripts/"+hash, &metadata); e != nil {
		return nil, e
	}
	if e := c.Blockfrost(ctx, "/scripts/"+hash+"/cbor", &wire); e != nil {
		return nil, e
	}
	s := &cardano.Script{CBOR: wire.CBOR, Language: map[string]string{"plutusV1": "PlutusV1", "plutusV2": "PlutusV2", "plutusV3": "PlutusV3", "timelock": "Native"}[metadata.Type]}
	if e := cardano.VerifyScript(s, hash); e != nil {
		return nil, e
	}
	return s, nil
}

type Protocol struct {
	MinFeeA                    int64                       `json:"minFeeA"`
	MinFeeB                    int64                       `json:"minFeeB"`
	MaxTxSize                  int64                       `json:"maxTxSize"`
	MaxValSize                 int64                       `json:"maxValSize"`
	KeyDeposit                 string                      `json:"keyDeposit"`
	PoolDeposit                string                      `json:"poolDeposit"`
	DrepDeposit                string                      `json:"drepDeposit"`
	GovActionDeposit           string                      `json:"govActionDeposit"`
	PriceMem                   float64                     `json:"priceMem"`
	PriceStep                  float64                     `json:"priceStep"`
	MaxTxExMem                 string                      `json:"maxTxExMem"`
	MaxTxExSteps               string                      `json:"maxTxExSteps"`
	CoinsPerUtxoByte           string                      `json:"coinsPerUtxoByte"`
	CollateralPercentage       int64                       `json:"collateralPercentage"`
	MaxCollateralInputs        int64                       `json:"maxCollateralInputs"`
	MinFeeRefScriptCostPerByte float64                     `json:"minFeeRefScriptCostPerByte"`
	CostModels                 map[string]map[string]int64 `json:"costModels"`
}

func text(v any) string {
	switch n := v.(type) {
	case string:
		return n
	case json.Number:
		return string(n)
	case float64:
		return strconv.FormatFloat(n, 'f', -1, 64)
	}
	return ""
}
func intField(d store.Document, k string) int64 {
	n, _ := strconv.ParseInt(text(d[k]), 10, 64)
	return n
}
func floatField(d store.Document, k string) float64 {
	n, _ := strconv.ParseFloat(text(d[k]), 64)
	return n
}
func (c *Client) Protocol(ctx context.Context) (Protocol, error) {
	if c.Remote != nil {
		return c.Remote.Protocol(ctx)
	}
	var primary store.Document
	if e := c.RPC(ctx, "queryLedgerState/protocolParameters", map[string]any{}, &primary); e == nil {
		if p, e := ProtocolFromOgmios(primary); e == nil {
			return p, nil
		}
	} else if isAdmissionFailure(e) {
		return Protocol{}, e
	}
	// A matching Blockfrost endpoint is the optional schema/outage fallback.
	var d store.Document
	e := c.Blockfrost(ctx, "/epochs/latest/parameters", &d)
	if e != nil {
		return Protocol{}, e
	}
	p := Protocol{MinFeeA: intField(d, "min_fee_a"), MinFeeB: intField(d, "min_fee_b"), MaxTxSize: intField(d, "max_tx_size"), MaxValSize: intField(d, "max_val_size"), KeyDeposit: text(d["key_deposit"]), PoolDeposit: text(d["pool_deposit"]), DrepDeposit: text(d["drep_deposit"]), GovActionDeposit: text(d["gov_action_deposit"]), PriceMem: floatField(d, "price_mem"), PriceStep: floatField(d, "price_step"), MaxTxExMem: text(d["max_tx_ex_mem"]), MaxTxExSteps: text(d["max_tx_ex_steps"]), CoinsPerUtxoByte: text(d["coins_per_utxo_size"]), CollateralPercentage: intField(d, "collateral_percent"), MaxCollateralInputs: intField(d, "max_collateral_inputs"), MinFeeRefScriptCostPerByte: floatField(d, "min_fee_ref_script_cost_per_byte"), CostModels: map[string]map[string]int64{}}
	models, ok := d["cost_models_raw"].(map[string]any)
	if !ok {
		models, _ = d["cost_models"].(map[string]any)
	}
	for _, name := range []string{"PlutusV1", "PlutusV2", "PlutusV3"} {
		p.CostModels[name] = map[string]int64{}
		switch m := models[name].(type) {
		case []any:
			for i, v := range m {
				n, e := strconv.ParseInt(text(v), 10, 64)
				if e != nil {
					return Protocol{}, errors.New("invalid cost model")
				}
				p.CostModels[name][strconv.Itoa(i)] = n
			}
		case map[string]any:
			for k, v := range m {
				n, e := strconv.ParseInt(text(v), 10, 64)
				if e != nil {
					return Protocol{}, errors.New("invalid cost model")
				}
				p.CostModels[name][k] = n
			}
		}
	}
	if p.DrepDeposit == "" {
		p.DrepDeposit = "0"
	}
	if p.GovActionDeposit == "" {
		p.GovActionDeposit = "0"
	}
	if err := validateProtocol(p); err != nil {
		return Protocol{}, err
	}
	return p, nil
}
func at(d any, keys ...string) any {
	for _, k := range keys {
		m, ok := d.(map[string]any)
		if !ok {
			return nil
		}
		d = m[k]
	}
	return d
}
func scalarInt(d any, keys ...string) int64 {
	n, _ := strconv.ParseInt(text(at(d, keys...)), 10, 64)
	return n
}
func rational(v any) float64 {
	var n, d string
	switch r := v.(type) {
	case string:
		p := strings.Split(r, "/")
		if len(p) != 2 {
			return -1
		}
		n, d = p[0], p[1]
	case []any:
		if len(r) != 2 {
			return -1
		}
		n, d = text(r[0]), text(r[1])
	default:
		return -1
	}
	a, e := strconv.ParseFloat(n, 64)
	if e != nil || math.IsNaN(a) || math.IsInf(a, 0) || a < 0 {
		return -1
	}
	b, e := strconv.ParseFloat(d, 64)
	if e != nil || b <= 0 || math.IsNaN(b) || math.IsInf(b, 0) {
		return -1
	}
	return a / b
}
func ProtocolFromOgmios(d store.Document) (Protocol, error) {
	p := Protocol{MinFeeA: scalarInt(d, "minFeeCoefficient"), MinFeeB: scalarInt(d, "minFeeConstant", "ada", "lovelace"), MaxTxSize: scalarInt(d, "maxTransactionSize", "bytes"), MaxValSize: scalarInt(d, "maxValueSize", "bytes"), KeyDeposit: text(at(d, "stakeCredentialDeposit", "ada", "lovelace")), PoolDeposit: text(at(d, "stakePoolDeposit", "ada", "lovelace")), DrepDeposit: text(at(d, "delegateRepresentativeDeposit", "ada", "lovelace")), GovActionDeposit: text(at(d, "governanceActionDeposit", "ada", "lovelace")), PriceMem: rational(at(d, "scriptExecutionPrices", "memory")), PriceStep: rational(at(d, "scriptExecutionPrices", "cpu")), MaxTxExMem: text(at(d, "maxExecutionUnitsPerTransaction", "memory")), MaxTxExSteps: text(at(d, "maxExecutionUnitsPerTransaction", "cpu")), CoinsPerUtxoByte: text(at(d, "minUtxoDepositCoefficient")), CollateralPercentage: scalarInt(d, "collateralPercentage"), MaxCollateralInputs: scalarInt(d, "maxCollateralInputs"), MinFeeRefScriptCostPerByte: floatField(map[string]any{"n": at(d, "minFeeReferenceScripts", "base")}, "n"), CostModels: map[string]map[string]int64{}}
	for _, name := range []string{"PlutusV1", "PlutusV2", "PlutusV3"} {
		key := map[string]string{"PlutusV1": "plutus:v1", "PlutusV2": "plutus:v2", "PlutusV3": "plutus:v3"}[name]
		rows, ok := at(d, "plutusCostModels", key).([]any)
		if !ok || len(rows) == 0 {
			return Protocol{}, errors.New("missing ordered cost model")
		}
		p.CostModels[name] = map[string]int64{}
		for i, v := range rows {
			n, e := strconv.ParseInt(text(v), 10, 64)
			if e != nil {
				return Protocol{}, errors.New("invalid cost model coefficient")
			}
			p.CostModels[name][strconv.Itoa(i)] = n
		}
	}
	if p.MinFeeA <= 0 || p.MinFeeB <= 0 || p.MaxTxSize <= 0 || p.MaxValSize <= 0 || p.PriceMem < 0 || p.PriceStep < 0 || p.CollateralPercentage <= 0 || p.MaxCollateralInputs <= 0 {
		return Protocol{}, errors.New("incomplete Ogmios protocol parameters")
	}
	for _, s := range []string{p.KeyDeposit, p.PoolDeposit, p.DrepDeposit, p.GovActionDeposit, p.MaxTxExMem, p.MaxTxExSteps, p.CoinsPerUtxoByte} {
		if !cardano.Decimal.MatchString(s) {
			return Protocol{}, errors.New("invalid protocol integer")
		}
	}
	for _, s := range []string{p.CoinsPerUtxoByte, p.MaxTxExMem, p.MaxTxExSteps} {
		n, _ := new(big.Int).SetString(s, 10)
		if n.Sign() <= 0 {
			return Protocol{}, errors.New("protocol limits must be positive")
		}
	}
	if err := validateProtocol(p); err != nil {
		return Protocol{}, err
	}
	return p, nil
}

type Evaluation struct {
	Tag    string `json:"tag"`
	Index  int64  `json:"index"`
	Memory string `json:"memory"`
	CPU    string `json:"cpu"`
}

func (c *Client) Evaluate(ctx context.Context, cbor string) ([]Evaluation, error) {
	if c.Remote != nil {
		return c.Remote.Evaluate(ctx, cbor)
	}
	if _, e := cardano.Bytes(cbor); e != nil {
		return nil, e
	}
	var rows []store.Document
	if e := c.RPC(ctx, "evaluateTransaction", map[string]any{"transaction": map[string]any{"cbor": cbor}}, &rows); e != nil {
		return nil, e
	}
	out := []Evaluation{}
	for _, r := range rows {
		v, ok := r["validator"].(map[string]any)
		if !ok {
			return nil, errors.New("invalid evaluation pointer")
		}
		budget, ok := r["budget"].(map[string]any)
		if !ok {
			return nil, errors.New("invalid evaluation budget")
		}
		tag := store.String(v, "purpose")
		tag = map[string]string{"spend": "spend", "mint": "mint", "publish": "cert", "withdraw": "reward", "vote": "vote", "propose": "propose"}[tag]
		if tag == "" {
			return nil, errors.New("unsupported evaluation purpose")
		}
		memory, cpu := text(budget["memory"]), text(budget["cpu"])
		if !cardano.Decimal.MatchString(memory) || !cardano.Decimal.MatchString(cpu) {
			return nil, errors.New("invalid execution units")
		}
		index, e := strconv.ParseInt(text(v["index"]), 10, 64)
		if e != nil || index < 0 || index > 4096 {
			return nil, errors.New("invalid redeemer index")
		}
		out = append(out, Evaluation{tag, index, memory, cpu})
	}
	return out, nil
}
func (c *Client) Submit(ctx context.Context, cbor string) (string, error) {
	if err := c.Config.Activation.RequireLive(); err != nil {
		return "", err
	}
	if c.Remote != nil {
		return c.Remote.Submit(ctx, cbor)
	}
	var result struct {
		Transaction struct {
			ID string `json:"id"`
		} `json:"transaction"`
	}
	if e := c.RPC(ctx, "submitTransaction", map[string]any{"transaction": map[string]any{"cbor": cbor}}, &result); e != nil {
		return "", e
	}
	if !cardano.Hash.MatchString(result.Transaction.ID) {
		return "", errors.New("invalid submitted transaction id")
	}
	return result.Transaction.ID, nil
}
func SumAssets(rows []cardano.UTxO) map[string]*big.Int {
	out := map[string]*big.Int{}
	for _, u := range rows {
		for _, a := range u.Assets {
			n, _ := new(big.Int).SetString(a.Quantity, 10)
			if n == nil {
				continue
			}
			if out[a.Unit] == nil {
				out[a.Unit] = new(big.Int)
			}
			out[a.Unit].Add(out[a.Unit], n)
		}
	}
	return out
}

func validateProtocol(p Protocol) error {
	if p.MinFeeA <= 0 || p.MinFeeB <= 0 || p.MaxTxSize <= 0 || p.MaxValSize <= 0 || p.MaxCollateralInputs <= 0 || p.CollateralPercentage <= 0 || len(p.CostModels["PlutusV3"]) == 0 {
		return errors.New("incomplete protocol parameters")
	}
	for _, f := range []float64{p.PriceMem, p.PriceStep, p.MinFeeRefScriptCostPerByte} {
		if math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
			return errors.New("invalid protocol price")
		}
	}
	for _, raw := range []string{p.KeyDeposit, p.PoolDeposit, p.DrepDeposit, p.GovActionDeposit, p.MaxTxExMem, p.MaxTxExSteps, p.CoinsPerUtxoByte} {
		if !cardano.Decimal.MatchString(raw) || len(raw) > 20 {
			return errors.New("invalid protocol integer")
		}
	}
	for _, raw := range []string{p.MaxTxExMem, p.MaxTxExSteps, p.CoinsPerUtxoByte} {
		n, _ := new(big.Int).SetString(raw, 10)
		if n.Sign() <= 0 {
			return errors.New("invalid protocol budget")
		}
	}
	return nil
}
