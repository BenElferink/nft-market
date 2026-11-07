// servicecert is an offline operator helper. It is deliberately excluded from
// service runtime images and never transmits certificates or private keys.
package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"math/big"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/benelferink/nft-market/backend/internal/serviceauth"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: servicecert ca|leaf --out-dir NEW_DIRECTORY [--ca-dir OFFLINE_CA --role ROLE --dns EXACT_HOSTS --days 30]")
	}
	flags := flag.NewFlagSet("servicecert", flag.ContinueOnError)
	out := flags.String("out-dir", "", "new directory; never overwritten")
	ca := flags.String("ca-dir", "", "offline CA directory (leaf only)")
	role := flags.String("role", "", "api, broker, authorizer or console")
	dns := flags.String("dns", "", "comma-separated exact service DNS names; no wildcard")
	days := flags.Int("days", 30, "leaf validity, 1 through 30 days")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected certificate arguments")
	}
	switch args[0] {
	case "ca":
		if *ca != "" || *role != "" || *dns != "" {
			return errors.New("CA creation does not accept leaf options")
		}
		return createCA(*out, time.Now().UTC())
	case "leaf":
		return createLeaf(*ca, *out, serviceauth.Role(*role), strings.Split(*dns, ","), *days, time.Now().UTC())
	default:
		return errors.New("unknown certificate operation")
	}
}
func serial() (*big.Int, error) { return rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128)) }
func createCA(out string, now time.Time) error {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	n, err := serial()
	if err != nil {
		return err
	}
	ca := &x509.Certificate{SerialNumber: n, Subject: pkix.Name{CommonName: "Aggro dedicated private service CA"}, NotBefore: now.Add(-5 * time.Minute), NotAfter: now.Add(365*24*time.Hour - 5*time.Minute), IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
	cert, err := x509.CreateCertificate(rand.Reader, ca, ca, pub, key)
	if err != nil {
		return err
	}
	return writeMaterial(out, "ca", cert, key, nil)
}

var dnsLabel = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

func validDNS(host string) bool {
	if host == "" || len(host) > 253 || net.ParseIP(host) != nil {
		return false
	}
	for _, part := range strings.Split(host, ".") {
		if !dnsLabel.MatchString(part) {
			return false
		}
	}
	return true
}
func createLeaf(caDir, out string, role serviceauth.Role, names []string, days int, now time.Time) error {
	switch role {
	case serviceauth.API, serviceauth.Broker, serviceauth.Authorizer, serviceauth.Console:
	default:
		return errors.New("invalid private service role")
	}
	if caDir == "" || days < 1 || days > 30 || len(names) == 0 || len(names) > 8 {
		return errors.New("offline CA, exact DNS names and leaf validity of 1-30 days required")
	}
	seen := map[string]bool{}
	for _, name := range names {
		if !validDNS(name) || seen[name] {
			return errors.New("invalid or duplicate exact service DNS name")
		}
		seen[name] = true
	}
	keyPair, err := tls.LoadX509KeyPair(filepath.Join(caDir, "ca.crt"), filepath.Join(caDir, "ca.key"))
	if err != nil {
		return errors.New("offline CA material unavailable")
	}
	if len(keyPair.Certificate) != 1 {
		return errors.New("expected one dedicated CA certificate")
	}
	ca, err := x509.ParseCertificate(keyPair.Certificate[0])
	if err != nil || !ca.IsCA || !ca.BasicConstraintsValid || ca.KeyUsage&x509.KeyUsageCertSign == 0 || ca.CheckSignatureFrom(ca) != nil {
		return errors.New("invalid dedicated CA certificate")
	}
	caKey, ok := keyPair.PrivateKey.(ed25519.PrivateKey)
	caPublic, pubOK := ca.PublicKey.(ed25519.PublicKey)
	if !ok || !pubOK || !bytes.Equal(caPublic, caKey.Public().(ed25519.PublicKey)) {
		return errors.New("dedicated CA must use its matching Ed25519 key")
	}
	expires := now.Add(time.Duration(days)*24*time.Hour - 5*time.Minute)
	if now.Before(ca.NotBefore) || expires.After(ca.NotAfter) {
		return errors.New("CA validity does not cover requested leaf lifetime")
	}
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	n, err := serial()
	if err != nil {
		return err
	}
	uri, err := url.Parse(role.URI())
	if err != nil {
		return err
	}
	leaf := &x509.Certificate{SerialNumber: n, Subject: pkix.Name{CommonName: "Aggro " + string(role)}, NotBefore: now.Add(-5 * time.Minute), NotAfter: expires, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth}, DNSNames: append([]string(nil), names...), URIs: []*url.URL{uri}, BasicConstraintsValid: true}
	cert, err := x509.CreateCertificate(rand.Reader, leaf, ca, pub, caKey)
	if err != nil {
		return err
	}
	return writeMaterial(out, "service", cert, key, keyPair.Certificate[0])
}
func writeMaterial(dir, prefix string, cert []byte, key ed25519.PrivateKey, ca []byte) error {
	if dir == "" || !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return errors.New("output must be a new absolute directory")
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		return errors.New("certificate output directory already exists or cannot be created")
	}
	success := false
	defer func() {
		if !success {
			_ = os.RemoveAll(dir)
		}
	}()
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	files := map[string][]byte{prefix + ".crt": pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert}), prefix + ".key": pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})}
	if ca != nil {
		files["ca.crt"] = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca})
	}
	for name, data := range files {
		f, err := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return errors.New("cannot create certificate material")
		}
		_, writeErr := f.Write(data)
		syncErr := f.Sync()
		closeErr := f.Close()
		if errors.Join(writeErr, syncErr, closeErr) != nil {
			return errors.New("cannot persist certificate material")
		}
	}
	success = true
	return nil
}
