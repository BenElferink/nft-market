// Package serviceauth authenticates private services with a dedicated CA and
// exact URI SAN identities. Possessing a certificate does not grant an operation.
package serviceauth

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"os"
)

type Role string

const (
	API        Role = "api"
	Broker     Role = "broker"
	Authorizer Role = "authorizer"
	Console    Role = "console"
)

func (r Role) valid() bool {
	return r == API || r == Broker || r == Authorizer || r == Console
}

func (r Role) URI() string { return "spiffe://aggro.internal/" + string(r) }

// Identity refuses ambiguous identities and never falls back to CommonName,
// headers, DNS suffix matching or an unverified certificate supplied by a caller.
func Identity(state *tls.ConnectionState) (Role, error) {
	if state == nil || len(state.VerifiedChains) == 0 || len(state.PeerCertificates) == 0 {
		return "", errors.New("verified private service certificate required")
	}
	leaf := state.PeerCertificates[0]
	if len(leaf.URIs) != 1 {
		return "", errors.New("exactly one private service URI SAN required")
	}
	for _, role := range []Role{API, Broker, Authorizer, Console} {
		if leaf.URIs[0].String() == role.URI() {
			return role, nil
		}
	}
	return "", errors.New("unknown private service identity")
}

type Credentials struct {
	CAFile, CertFile, KeyFile string
	Role                      Role
}

func (c Credentials) material() (tls.Certificate, *x509.CertPool, error) {
	if !c.Role.valid() || c.CAFile == "" || c.CertFile == "" || c.KeyFile == "" {
		return tls.Certificate{}, nil, errors.New("private service role and TLS files required")
	}
	cert, err := tls.LoadX509KeyPair(c.CertFile, c.KeyFile)
	if err != nil {
		return tls.Certificate{}, nil, errors.New("private service key pair unavailable")
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil || len(leaf.URIs) != 1 || leaf.URIs[0].String() != c.Role.URI() {
		return tls.Certificate{}, nil, errors.New("local certificate does not match configured private service role")
	}
	raw, err := os.ReadFile(c.CAFile)
	if err != nil {
		return tls.Certificate{}, nil, errors.New("private service CA unavailable")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(raw) {
		return tls.Certificate{}, nil, errors.New("invalid private service CA")
	}
	return cert, roots, nil
}

func (c Credentials) ServerTLS() (*tls.Config, error) {
	cert, roots, err := c.material()
	if err != nil {
		return nil, err
	}
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
		ClientCAs:    roots,
		ClientAuth:   tls.RequireAndVerifyClientCert,
		VerifyConnection: func(state tls.ConnectionState) error {
			_, err := Identity(&state)
			return err
		},
	}, nil
}

func (c Credentials) ClientTLS(serverName string, peer Role) (*tls.Config, error) {
	if serverName == "" || !peer.valid() {
		return nil, errors.New("exact private server hostname and role required")
	}
	cert, roots, err := c.material()
	if err != nil {
		return nil, err
	}
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
		RootCAs:      roots,
		ServerName:   serverName,
		VerifyConnection: func(state tls.ConnectionState) error {
			role, err := Identity(&state)
			if err != nil {
				return err
			}
			if role != peer {
				return errors.New("unexpected private server role")
			}
			return nil
		},
	}, nil
}

// Allow is an explicit per-operation authorization boundary, independent of TLS.
func Allow(next http.Handler, roles ...Role) http.Handler {
	allowed := make(map[Role]bool, len(roles))
	for _, role := range roles {
		if role.valid() {
			allowed[role] = true
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		role, err := Identity(r.TLS)
		if err != nil || !allowed[role] {
			http.Error(w, "private service identity denied", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}
