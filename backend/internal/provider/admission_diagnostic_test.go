package provider

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
)

// Exercise real rejected WebSocket upgrades, including the library's buffered
// body, typed errors, public-slot release and unchanged shared cooldown.
func TestOgmiosAdmissionDiagnostic(t *testing.T) {
	for _, test := range []struct {
		name, body, category string
	}{
		{"connections", `{"message":"Too many connections"}`, "connection-limit"},
		{"connection limit", "Connection limit exceeded. Contact support.", "connection-limit"},
		{"maximum", "Maximum number of connections reached", "connection-limit"},
		{"rate", `{"error":"Rate limit exceeded"}`, "rate-limit"},
		{"quota", "Monthly quota exhausted", "quota-limit"},
		{"unspecified requests", "Too many requests", "unspecified"},
		{"unspecified blank", "", "unspecified"},
		{"cooccurrence", "Connection healthy; request limit exceeded", "unspecified"},
		{"corporate substring", "Corporate plan limit exceeded", "unspecified"},
		{"separate substring", "Separate quota exhausted", "quota-limit"},
		{"negation between", "Connection limit not exceeded", "unspecified"},
		{"negation after", "Connection limit exceeded is false", "unspecified"},
		{"contraction", "Connection limit isn't exceeded", "unspecified"},
		{"curly contraction", "Connection limit exceeded? That isn’t true", "unspecified"},
		{"conditional", "If connection limit exceeded, try later", "unspecified"},
		{"ambiguity", "Connection limit exceeded; quota exhausted", "unspecified"},
		{"ambiguity negated", "Connection limit reached; rate limit not exceeded", "unspecified"},
		{"embedded digit", "Connection 12 limit exceeded", "unspecified"},
		{"prefix", "Disconnection limit exceeded", "unspecified"},
		{"suffix", "Connection limit exceededness", "unspecified"},
		{"truncated", "Connection limit exceeded" + strings.Repeat(" ", 1024) + "not", "unspecified"},
		{"reason beyond bound", strings.Repeat(" ", 1024) + "Quota exceeded", "unspecified"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("dmtr-api-key") != "private-key" {
					t.Error("lost authenticated upgrade")
				}
				w.Header().Set("Retry-After", "45")
				w.Header().Set("Private-Header", "private-header")
				w.WriteHeader(http.StatusTooManyRequests)
				fmt.Fprint(w, test.body+" private-body")
			}))
			defer server.Close()
			c := New(config.Config{OgmiosURL: server.URL + "/private-url?token=private-token", OgmiosKey: "private-key"})
			session, err := c.Connect(WithPublicBudget(context.Background()))
			want := fmt.Sprintf("Ogmios connection failed: upstream HTTP status 429 (admission=%s retry_after_seconds=45)", test.category)
			var status HTTPError
			if session != nil || err == nil || err.Error() != want || !errors.As(err, &status) || status.Status != 429 {
				t.Fatalf("unexpected rejected-upgrade diagnostic: session=%v err=%v", session, err)
			}
			if c.publicBudget.active.Load() != 0 {
				t.Fatal("rejected upgrade leaked public slot")
			}
			c.handshakeMu.Lock()
			remaining := time.Until(c.handshakeAfter)
			c.handshakeMu.Unlock()
			if remaining <= 0 || remaining > 30*time.Second {
				t.Fatal("diagnostic changed fixed cooldown", remaining)
			}
		})
	}
}

func TestAdmissionRetryAfterAcceptsOnlyOneBoundedNumericValue(t *testing.T) {
	for _, test := range []struct {
		name   string
		values []string
		want   int
	}{
		{"missing", nil, 0},
		{"zero", []string{"0"}, 0},
		{"valid", []string{"30"}, 30},
		{"upper boundary", []string{"3600"}, 3600},
		{"too large", []string{"3601"}, 0},
		{"leading plus", []string{"+30"}, 0},
		{"negative", []string{"-30"}, 0},
		{"duplicate", []string{"30", "30"}, 0},
		{"conflicting", []string{"30", "60"}, 0},
		{"comma combined", []string{"30, 60"}, 0},
		{"date", []string{"Wed, 21 Oct 2026 07:28:00 GMT"}, 0},
		{"decimal", []string{"30.0"}, 0},
		{"unicode digit", []string{"٣٠"}, 0},
		{"whitespace", []string{" 30 "}, 0},
		{"huge", []string{strings.Repeat("9", 1024)}, 0},
		{"secret", []string{"private-header"}, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := &http.Response{Header: http.Header{"Retry-After": test.values}}
			err := ogmiosAdmissionFailure(response)
			want := fmt.Sprintf("upstream HTTP status 429 (admission=unspecified retry_after_seconds=%d)", test.want)
			if err.Error() != want {
				t.Fatal("untrusted header escaped numeric-only diagnostic", err)
			}
		})
	}
}

type countedAdmissionBody struct {
	reader io.Reader
	read   int
	closed bool
}

func (b *countedAdmissionBody) Read(p []byte) (int, error) {
	n, err := b.reader.Read(p)
	b.read += n
	return n, err
}
func (b *countedAdmissionBody) Close() error { b.closed = true; return nil }

func TestAdmissionDiagnosticBoundsAndClosesBody(t *testing.T) {
	body := &countedAdmissionBody{reader: strings.NewReader("Connection limit exceeded" + strings.Repeat("private-body", 1024))}
	err := ogmiosAdmissionFailure(&http.Response{Body: body})
	if body.read != 1024 || !body.closed || err.Error() != "upstream HTTP status 429 (admission=unspecified retry_after_seconds=0)" {
		t.Fatal("unbounded, unclosed or unsafe admission body", body.read, body.closed, err)
	}
	partial := &countedAdmissionBody{reader: io.MultiReader(strings.NewReader("Rate limit exceeded"), iotest.ErrReader(errors.New("private read error")))}
	err = ogmiosAdmissionFailure(&http.Response{Body: partial})
	if !partial.closed || err.Error() != "upstream HTTP status 429 (admission=unspecified retry_after_seconds=0)" {
		t.Fatal("partial body classified or read error leaked", partial.closed, err)
	}
}

func TestOgmiosAdmissionDuplicateRetryAfterIsDiagnosticOnly(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Retry-After", "30")
		w.Header().Add("Retry-After", "3600")
		w.WriteHeader(http.StatusTooManyRequests)
		fmt.Fprint(w, "Too many connections")
	}))
	defer server.Close()
	c := New(config.Config{OgmiosURL: server.URL})
	_, err := c.Connect(context.Background())
	if err == nil || err.Error() != "Ogmios connection failed: upstream HTTP status 429 (admission=connection-limit retry_after_seconds=0)" {
		t.Fatal("duplicate HTTP headers entered diagnostic", err)
	}
	c.handshakeMu.Lock()
	remaining := time.Until(c.handshakeAfter)
	c.handshakeMu.Unlock()
	if remaining <= 0 || remaining > 30*time.Second {
		t.Fatal("upstream headers changed fixed cooldown", remaining)
	}
}

// websocket.Dial returns a buffered body but discards the original transfer
// read error. Exercise actual incomplete transfers so a positive prefix cannot
// classify a response whose missing tail might negate or contradict it.
func TestOgmiosAdmissionRequiresKnownCompleteWireBody(t *testing.T) {
	for _, test := range []struct {
		name, headers, encodedBody string
	}{
		{"truncated content length", "Content-Length: 256\r\n", "Too many connections"},
		{"interrupted chunked", "Transfer-Encoding: chunked\r\n", "14\r\nToo many connections\r\n"},
		{"complete unknown length", "Transfer-Encoding: chunked\r\n", "14\r\nToo many connections\r\n0\r\n\r\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, _, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				defer conn.Close()
				fmt.Fprintf(conn, "HTTP/1.1 429 Too Many Requests\r\n%sRetry-After: 45\r\nConnection: close\r\n\r\n%s", test.headers, test.encodedBody)
			}))
			defer server.Close()
			c := New(config.Config{OgmiosURL: server.URL})
			_, err := c.Connect(WithPublicBudget(context.Background()))
			var status HTTPError
			if err == nil || err.Error() != "Ogmios connection failed: upstream HTTP status 429 (admission=unspecified retry_after_seconds=45)" || !errors.As(err, &status) || status.Status != 429 {
				t.Fatal("unproven response completeness entered diagnostic", err)
			}
			if c.publicBudget.active.Load() != 0 {
				t.Fatal("incomplete transfer leaked public slot")
			}
		})
	}
}
