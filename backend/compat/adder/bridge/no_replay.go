package bridge

import (
	"errors"
	"io"
	"net/http"
	"strings"
)

var errReplayRefused = errors.New("upstream request replay refused")

// Each RPC has already consumed one shared admission. x/net/http2 retries
// REFUSED_STREAM/GOAWAY internally, including empty SDK unary request bodies.
// Preserve the first body, but make every rewind fail before another dispatch.
type noReplayTransport struct{ base http.RoundTripper }
type firstBody struct{ io.ReadCloser }

func (t noReplayTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	r := request.Clone(request.Context())
	body := request.Body
	if body == nil {
		body = io.NopCloser(strings.NewReader(""))
	}
	r.Body = firstBody{body} // Must not equal http.NoBody, even for an empty RPC.
	r.GetBody = func() (io.ReadCloser, error) { return nil, errReplayRefused }
	return t.base.RoundTrip(r)
}
