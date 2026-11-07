package broker

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/serviceauth"
)

// Client has no provider credentials or generic remote call API. Its origin and
// peer are frozen by startup configuration, and redirects/proxies are disabled.
type Client struct {
	origin string
	http   *http.Client
	role   serviceauth.Role
}

func NewClient(origin string, credentials serviceauth.Credentials) (*Client, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" || u.RawPath != "" || u.ForceQuery {
		return nil, errors.New("exact HTTPS broker origin required")
	}
	if credentials.Role != serviceauth.API && credentials.Role != serviceauth.Authorizer {
		return nil, errors.New("broker client role denied")
	}
	tlsConfig, err := credentials.ClientTLS(u.Hostname(), serviceauth.Broker)
	if err != nil {
		return nil, err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.TLSClientConfig = tlsConfig
	transport.MaxConnsPerHost = 8
	transport.MaxIdleConnsPerHost = 8
	return &Client{origin: strings.TrimSuffix(origin, "/"), role: credentials.Role, http: &http.Client{Transport: transport, Timeout: 45 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("broker redirects refused") }}}, nil
}
func (c *Client) Close() { c.http.CloseIdleConnections() }

func (c *Client) call(ctx context.Context, op string, input, out any) error {
	if op == "submit" && c.role != serviceauth.Authorizer {
		return errDenied
	}
	raw, err := json.Marshal(input)
	if err != nil || len(raw) > maxRequest {
		return errInvalid
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.origin+"/v1/"+op, bytes.NewReader(raw))
	if err != nil {
		return errors.New("invalid broker request")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	var refund func(int64)
	allowance := int64(0)
	if c.role == serviceauth.API {
		allowance, refund = provider.ReserveRemoteBudget(ctx)
		defer refund(0)
		if allowance <= 0 {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return provider.ErrPublicBudget
		}
		req.Header.Set(allowanceHeader, strconv.FormatInt(allowance, 10))
		class := provider.RemoteAdmissionClass(ctx)
		if class != provider.AdmissionPublic && class != provider.AdmissionBatch && class != provider.AdmissionTransaction {
			class = provider.AdmissionPublic
		}
		req.Header.Set(classHeader, strconv.Itoa(int(class)))
	}
	response, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("private broker transport unavailable")
	}
	defer response.Body.Close()
	if refund != nil {
		remaining, e := strconv.ParseInt(response.Header.Get(budgetHeader), 10, 64)
		if e == nil && remaining >= 0 && remaining <= allowance {
			refund(remaining)
		}
	}
	bound := int64(maxResponse)
	if response.StatusCode != http.StatusOK {
		bound = 4096
	}
	raw, err = io.ReadAll(io.LimitReader(response.Body, bound+1))
	if err != nil {
		return errors.New("private broker response unavailable")
	}
	if int64(len(raw)) > bound {
		return provider.ErrResponseTooLarge
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	d.DisallowUnknownFields()
	if response.StatusCode != http.StatusOK {
		var e wireError
		if d.Decode(&e) != nil || d.Decode(new(any)) != io.EOF {
			return errors.New("invalid broker error response")
		}
		return decodeError(e)
	}
	if d.Decode(out) != nil || d.Decode(new(any)) != io.EOF {
		return errors.New("invalid broker response")
	}
	return nil
}

func (c *Client) Verify(ctx context.Context, addresses []string) error {
	var out struct{}
	return c.call(ctx, "verify", addressesRequest{addresses}, &out)
}
func (c *Client) OwnerSnapshot(ctx context.Context, unit string) ([]cardano.UTxO, error) {
	if c.role != serviceauth.API {
		return nil, errDenied
	}
	var out []cardano.UTxO
	err := c.call(ctx, "owner-snapshot", unitRequest{unit}, &out)
	return out, err
}
func (c *Client) HolderSnapshot(ctx context.Context, refs []cardano.Ref, history ...provider.Point) ([]cardano.UTxO, provider.Point, error) {
	var out holderResponse
	err := c.call(ctx, "holder-snapshot", holderRequest{refs, history}, &out)
	return out.Outputs, out.Point, err
}
func (c *Client) ExpiredUnspent(ctx context.Context, tx *cardano.Transaction) (bool, error) {
	if tx == nil || tx.Ledger == nil {
		return false, errInvalid
	}
	// ParseTransaction's ledger retains the original envelope CBOR. Never rebuild
	// the body/witnesses through JSON or a normalized protobuf representation.
	var out bool
	err := c.call(ctx, "expired-unspent", cborRequest{hex.EncodeToString(tx.Ledger.Cbor())}, &out)
	return out, err
}

func (c *Client) Protocol(ctx context.Context) (provider.Protocol, error) {
	var out provider.Protocol
	err := c.call(ctx, "protocol", struct{}{}, &out)
	return out, err
}

func (c *Client) Tip(ctx context.Context) (int64, error) {
	var out int64
	err := c.call(ctx, "tip", struct{}{}, &out)
	return out, err
}

func (c *Client) ChainContext(ctx context.Context) (provider.ChainContext, error) {
	var out provider.ChainContext
	err := c.call(ctx, "clock", struct{}{}, &out)
	return out, err
}

func (c *Client) Resolve(ctx context.Context, refs []cardano.Ref) ([]cardano.UTxO, error) {
	var out []cardano.UTxO
	err := c.call(ctx, "resolve", refsRequest{refs}, &out)
	return out, err
}

func (c *Client) ByRef(ctx context.Context, refs []cardano.Ref) ([]cardano.UTxO, error) {
	var out []cardano.UTxO
	err := c.call(ctx, "by-ref", refsRequest{refs}, &out)
	return out, err
}

func (c *Client) ResolveAddresses(ctx context.Context, addresses []string) ([]cardano.UTxO, error) {
	var out []cardano.UTxO
	err := c.call(ctx, "resolve-addresses", addressesRequest{addresses}, &out)
	return out, err
}

func (c *Client) UTxOs(ctx context.Context, address, unit string) ([]cardano.UTxO, error) {
	var out []cardano.UTxO
	err := c.call(ctx, "utxos", addressRequest{address, unit}, &out)
	return out, err
}

func (c *Client) RawUTxOs(ctx context.Context, address, unit string) ([]cardano.UTxO, error) {
	var out []cardano.UTxO
	err := c.call(ctx, "raw-utxos", addressRequest{address, unit}, &out)
	return out, err
}

func (c *Client) ByUnit(ctx context.Context, unit string) ([]cardano.UTxO, error) {
	var out []cardano.UTxO
	err := c.call(ctx, "by-unit", unitRequest{unit}, &out)
	return out, err
}

func (c *Client) RawByUnit(ctx context.Context, unit string) ([]cardano.UTxO, error) {
	var out []cardano.UTxO
	err := c.call(ctx, "raw-by-unit", unitRequest{unit}, &out)
	return out, err
}

func (c *Client) Datum(ctx context.Context, hash string) (string, error) {
	var out string
	err := c.call(ctx, "datum", hashRequest{hash}, &out)
	return out, err
}

func (c *Client) Script(ctx context.Context, hash string) (*cardano.Script, error) {
	var out *cardano.Script
	err := c.call(ctx, "script", hashRequest{hash}, &out)
	return out, err
}

func (c *Client) TransactionMatches(ctx context.Context, hash string) ([]provider.Match, error) {
	var out []provider.Match
	err := c.call(ctx, "transaction-matches", hashRequest{hash}, &out)
	return out, err
}

func (c *Client) CanonicalPoint(ctx context.Context, point provider.Point) (bool, error) {
	var out bool
	err := c.call(ctx, "canonical-point", pointRequest{point}, &out)
	return out, err
}

func (c *Client) Evaluate(ctx context.Context, cbor string) ([]provider.Evaluation, error) {
	var out []provider.Evaluation
	err := c.call(ctx, "evaluate", cborRequest{cbor}, &out)
	return out, err
}

func (c *Client) Submit(ctx context.Context, cbor string) (string, error) {
	var out string
	err := c.call(ctx, "submit", cborRequest{cbor}, &out)
	return out, err
}

var _ provider.Remote = (*Client)(nil)
