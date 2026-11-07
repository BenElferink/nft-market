package feeauthorizer

import (
	"errors"
	"net/http"
)

// Only the configured origin and verified TLS connection identify this boundary.
// Request headers cannot replace or override the peer certificate identity.
func (s *Server) privateContext(r *http.Request) error {
	endpoint, err := privateOrigin(s.Origin)
	if err != nil || r.Host != endpoint.Host || r.TLS == nil {
		return errors.New("private authorizer requires its exact mTLS origin")
	}
	for _, header := range []string{"Origin", "Forwarded", "X-Forwarded-Host", "X-Forwarded-Proto", "Authorization", "X-Serverless-Authorization"} {
		if len(r.Header.Values(header)) != 0 {
			return errors.New("private mTLS requests cannot carry forwarded or bearer identity")
		}
	}
	return nil
}
