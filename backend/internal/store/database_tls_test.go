package store

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/jackc/pgx/v5/pgproto3"
	"github.com/jackc/pgx/v5/pgxpool"
)

func postgresTLSFixture(t *testing.T) (string, string, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	certificate := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "disposable PostgreSQL TLS fixture"}, DNSNames: []string{"db.fixture.example"}, NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, IsCA: true, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, certificate, certificate, public, private)
	if err != nil {
		t.Fatal(err)
	}
	ca := filepath.Join(t.TempDir(), "database-ca.pem")
	if err = os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	accepts, startups := &atomic.Int32{}, &atomic.Int32{}
	go func() {
		for {
			peer, err := l.Accept()
			if err != nil {
				return
			}
			accepts.Add(1)
			go func() {
				defer peer.Close()
				_ = peer.SetDeadline(time.Now().Add(3 * time.Second))
				backend := pgproto3.NewBackend(peer, peer)
				message, err := backend.ReceiveStartupMessage()
				if err != nil {
					return
				}
				if _, ok := message.(*pgproto3.SSLRequest); !ok {
					return
				}
				if _, err = peer.Write([]byte("S")); err != nil {
					return
				}
				secure := tls.Server(peer, &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: private}}})
				if err = secure.Handshake(); err != nil {
					return
				}
				backend = pgproto3.NewBackend(secure, secure)
				if _, err = backend.ReceiveStartupMessage(); err != nil {
					return
				}
				startups.Add(1)
				backend.Send(&pgproto3.AuthenticationOk{})
				backend.Send(&pgproto3.ParameterStatus{Name: "server_version", Value: "16.0"})
				backend.Send(&pgproto3.ParameterStatus{Name: "client_encoding", Value: "UTF8"})
				backend.Send(&pgproto3.BackendKeyData{ProcessID: 1, SecretKey: []byte{0, 0, 0, 1}})
				backend.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
				if backend.Flush() != nil {
					return
				}
				for {
					message, err = backend.Receive()
					if err != nil {
						return
					}
					switch message.(type) {
					case *pgproto3.Terminate:
						return
					case *pgproto3.Query:
						backend.Send(&pgproto3.CommandComplete{CommandTag: []byte("SELECT 1")})
						backend.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
						if backend.Flush() != nil {
							return
						}
					default:
						return
					}
				}
			}()
		}
	}()
	return ca, l.Addr().String(), accepts, startups
}
func TestVerifiedTLSAcceptsOnlyPinnedHostnameWithoutPlainFallback(t *testing.T) {
	for _, name := range []string{"db.fixture.example", "wrong.fixture.example"} {
		t.Run(name, func(t *testing.T) {
			ca, target, accepts, startups := postgresTLSFixture(t)
			pc, err := databasePoolConfig(config.Config{DatabaseURL: "postgresql://fixture@db.fixture.example/fixture", DatabaseCA: ca, DatabaseServerName: name})
			if err != nil {
				t.Fatal(err)
			}
			if pc.ConnConfig.TLSConfig == nil || pc.ConnConfig.TLSConfig.InsecureSkipVerify || pc.ConnConfig.TLSConfig.ServerName != name || len(pc.ConnConfig.Fallbacks) != 0 {
				t.Fatal("verified TLS lost its identity boundary")
			}
			pc.ConnConfig.LookupFunc = func(context.Context, string) ([]string, error) { return []string{"127.0.0.1"}, nil }
			pc.ConnConfig.DialFunc = func(ctx context.Context, _ string, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "tcp", target)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			pool, err := pgxpool.NewWithConfig(ctx, pc)
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			err = pool.Ping(ctx)
			if name == "db.fixture.example" {
				if err != nil || startups.Load() != 1 {
					t.Fatal("valid pinned TLS failed", err, startups.Load())
				}
			} else {
				if err == nil || startups.Load() != 0 || accepts.Load() != 1 {
					t.Fatal("wrong certificate identity fell back to plaintext/another peer", err, startups.Load(), accepts.Load())
				}
			}
		})
	}
}
