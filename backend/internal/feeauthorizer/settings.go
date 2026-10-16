package feeauthorizer

import (
	"errors"
	"net"
	"net/url"
	"os"
	"strings"
)

type Settings struct{ URL, Audience, CallerEmail, CAFile, KMSVersion, TLSCert, TLSKey, Listen string }

func LoadSettings() (Settings, error) {
	s := Settings{URL: os.Getenv("FEE_AUTHORIZER_URL"), Audience: os.Getenv("FEE_AUTHORIZER_AUDIENCE"), CallerEmail: os.Getenv("FEE_AUTHORIZER_CALLER_EMAIL"), CAFile: os.Getenv("FEE_AUTHORIZER_CA_FILE"), KMSVersion: os.Getenv("FEE_AUTHORIZER_KMS_KEY_VERSION"), TLSCert: os.Getenv("FEE_AUTHORIZER_TLS_CERT"), TLSKey: os.Getenv("FEE_AUTHORIZER_TLS_KEY"), Listen: os.Getenv("FEE_AUTHORIZER_LISTEN")}
	if s.Listen == "" {
		s.Listen = ":8443"
	}
	if s.URL == "" && s.Audience == "" && s.KMSVersion == "" {
		return s, nil
	}
	u, e := url.Parse(s.URL)
	if e != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || s.Audience != s.URL {
		return s, errors.New("fee authorizer requires exact HTTPS endpoint and audience")
	}
	if s.CallerEmail != "" && (!strings.HasSuffix(s.CallerEmail, ".iam.gserviceaccount.com") || strings.ContainsAny(s.CallerEmail, " \n\r")) {
		return s, errors.New("invalid fee authorizer caller identity")
	}
	if _, _, e = net.SplitHostPort(s.Listen); e != nil {
		return s, errors.New("invalid fee authorizer listen address")
	}
	return s, nil
}
