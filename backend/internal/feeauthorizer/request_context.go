package feeauthorizer

import (
	"errors"
	"net/http"
)

// Request headers cannot establish the platform boundary or select transport.
// IAM/internal ingress are independently enforced by the deployment, and the
// intact Google-signed Authorization token is independently checked by caller.
func (s *Server) privateContext(r *http.Request) error {
	mode := s.Transport
	if mode == "" {
		if s.VerifyCaller != nil {
			return nil // The existing explicit local fixture hook.
		}
		mode = ApplicationTLS
	}
	endpoint, err := (Settings{URL: s.Audience, Audience: s.Audience, Transport: mode}).endpoint()
	if err != nil || r.Host != endpoint.Host || len(r.Header.Values("Origin")) != 0 || len(r.Header.Values("Forwarded")) != 0 {
		return errors.New("private authorizer request context differs from its configured origin")
	}
	if values := r.Header.Values("X-Forwarded-Host"); len(values) != 0 && (len(values) != 1 || values[0] != endpoint.Host) {
		return errors.New("private authorizer forwarded host differs from its configured origin")
	}
	proto := r.Header.Values("X-Forwarded-Proto")
	if len(proto) != 0 && (len(proto) != 1 || proto[0] != "https") {
		return errors.New("private authorizer forwarded scheme differs from HTTPS")
	}
	switch mode {
	case ApplicationTLS:
		if r.TLS == nil {
			return errors.New("private authorizer requires application TLS")
		}
	case CloudRunPlatformTLS:
		if r.TLS != nil || len(proto) != 1 {
			return errors.New("private authorizer requires its configured platform TLS boundary")
		}
	default:
		return errors.New("unsupported private authorizer transport")
	}
	return nil
}
