// Package config owns backend-only configuration. No credentials are public DTOs.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/benelferink/nft-market/backend/internal/nftcdn"
	"github.com/benelferink/nft-market/backend/registry"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Script struct {
	CBOR     string `json:"cbor"`
	Hash     string `json:"hash"`
	Address  string `json:"address"`
	Language string `json:"language"`
}
type Release struct {
	ID                      string            `json:"id"`
	Network                 string            `json:"network"`
	Seed                    string            `json:"seed"`
	BlueprintSHA256         string            `json:"blueprintSha256"`
	ServiceAddress          string            `json:"serviceAddress"`
	FeeAuthorizationKeyHash string            `json:"feeAuthorizationKeyHash,omitempty"`
	ServiceFeeVersion       string            `json:"serviceFeeVersion,omitempty"`
	Scripts                 map[string]Script `json:"scripts"`
}
type Public struct {
	Benefits         Benefits `json:"benefits"`
	Network          string   `json:"network"`
	NetworkMagic     uint32   `json:"networkMagic"`
	StorefrontOrigin string   `json:"storefrontOrigin"`
	APIOrigin        string   `json:"apiOrigin"`
	Release          *Release `json:"release"`
	TradingAvailable bool     `json:"tradingAvailable"`
}
type Config struct {
	BrokerMode                                   string
	Activation                                   Activation
	Runtime                                      DatabaseRuntime
	ProviderAdmission                            ProviderAdmission
	UTxORPCURL, UTxORPCKey                       string
	AdderBridgePath, UTxORPCKeyHeader            string
	UTxORPCOriginalCBOR, UTxORPCMeteringVerified bool
	DatabaseMaxConnections                       int32

	BlockfrostFallbackUntil                                         time.Time
	HistorySource                                                   string
	Public                                                          Public
	DatabaseURL, DatabaseCA, DatabaseServerName                     string
	KupoURL, KupoKey, OgmiosURL, OgmiosKey, BlockfrostKey, KoiosURL string
	MediaBucket, Listen, ADAUSDOverride                             string
	RequestTimeout                                                  time.Duration
	AllowedOrigins                                                  map[string]bool
	// NFTCDNKey is the nftcdn mainnet HMAC key; empty means the image proxy is off.
	NFTCDNKey nftcdn.Key
}

func Load() (Config, error) { return load("") }

// Only the workload-aware loader can admit an explicitly disarmed Render
// broker without validating an ingestion source. Direct Load stays strict.
func load(command string) (Config, error) {
	network := strings.TrimSpace(os.Getenv("NETWORK"))
	if network == "" {
		network = "mainnet"
	}
	magic, ok := map[string]uint32{"mainnet": 764824073, "preprod": 1, "preview": 2}[network]
	if !ok {
		return Config{}, errors.New("invalid NETWORK")
	}
	c := Config{HistorySource: env("HISTORY_SOURCE", "ogmios"), Public: Public{Network: network, NetworkMagic: magic, StorefrontOrigin: env("STOREFRONT_ORIGIN", "https://aggro.pro"), APIOrigin: env("API_ORIGIN", "https://api.aggro.pro")},
		DatabaseURL: os.Getenv("DATABASE_URL"), DatabaseCA: os.Getenv("DATABASE_SSL_CA_FILE"), DatabaseServerName: os.Getenv("DATABASE_SSL_SERVERNAME"),
		KupoURL: os.Getenv("KUPO_URL"), KupoKey: os.Getenv("KUPO_API_KEY"), OgmiosURL: os.Getenv("OGMIOS_URL"), OgmiosKey: os.Getenv("OGMIOS_API_KEY"),
		BlockfrostKey: os.Getenv("BLOCKFROST_PROJECT_ID"), KoiosURL: env("KOIOS_URL", "https://api.koios.rest/api/v1"), MediaBucket: os.Getenv("MEDIA_BUCKET"), Listen: env("LISTEN", ":8080"), ADAUSDOverride: os.Getenv("ADA_USD_RATE"), RequestTimeout: 20 * time.Second, AllowedOrigins: map[string]bool{}}
	var activationErr error
	c.Activation, activationErr = loadActivation()
	if activationErr != nil {
		return c, activationErr
	}
	if err := c.loadBrokerMode(command); err != nil {
		return c, err
	}
	if err := c.loadMediaCDN(); err != nil {
		return c, err
	}
	var listenErr error
	c.Listen, listenErr = loadListen(":8080")
	if listenErr != nil {
		return c, listenErr
	}
	if raw := strings.TrimSpace(os.Getenv("BLOCKFROST_FALLBACK_UNTIL")); raw != "" {
		until, err := time.Parse(time.RFC3339, raw)
		if err != nil || until.After(time.Now().Add(time.Hour)) {
			return c, errors.New("BLOCKFROST_FALLBACK_UNTIL must be RFC3339 and at most one hour ahead")
		}
		if until.After(time.Now()) && c.BlockfrostKey == "" {
			return c, errors.New("Blockfrost emergency window requires BLOCKFROST_PROJECT_ID")
		}
		c.BlockfrostFallbackUntil = until
	}
	if err := c.loadProviderAdmission(); err != nil {
		return c, err
	}
	if c.HistorySource != "ogmios" && c.HistorySource != "kupo" && c.HistorySource != "adder" {
		return c, errors.New("invalid HISTORY_SOURCE")
	}
	for _, origin := range []string{c.Public.StorefrontOrigin, c.Public.APIOrigin} {
		u, e := url.Parse(origin)
		if e != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" || (u.Scheme != "https" && !(u.Scheme == "http" && Loopback(u.Hostname()))) {
			return c, fmt.Errorf("invalid public origin")
		}
	}
	c.Public.Benefits = HolderBenefits(network)
	c.AllowedOrigins[c.Public.StorefrontOrigin] = true
	if os.Getenv("ALLOW_LOCALHOST") == "true" {
		c.AllowedOrigins["http://localhost:3000"] = true
		c.AllowedOrigins["http://127.0.0.1:3000"] = true
	}
	for _, raw := range []string{c.KupoURL, c.OgmiosURL, c.KoiosURL, c.UTxORPCURL} {
		if raw == "" {
			continue
		}
		u, e := url.Parse(raw)
		if e != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || ((u.Scheme != "https" && u.Scheme != "wss") && !((u.Scheme == "http" || u.Scheme == "ws") && Loopback(u.Hostname()))) {
			return c, errors.New("invalid configured provider URL")
		}
	}
	if path := os.Getenv("CONTRACT_RELEASE_FILE"); path != "" {
		b, e := os.ReadFile(path)
		if e != nil {
			return c, e
		}
		var r Release
		d := json.NewDecoder(strings.NewReader(string(b)))
		d.DisallowUnknownFields()
		if e = d.Decode(&r); e != nil {
			return c, e
		}
		if r.Network != network || r.ID == "" || !regexp.MustCompile(`^[a-f0-9]{64}#[0-9]{1,5}$`).MatchString(r.Seed) || !regexp.MustCompile(`^[a-f0-9]{64}$`).MatchString(r.BlueprintSHA256) {
			return c, errors.New("invalid contract release identity")
		}
		seedIndex, err := strconv.ParseUint(strings.Split(r.Seed, "#")[1], 10, 16)
		if err != nil || seedIndex > 65535 {
			return c, errors.New("invalid contract seed index")
		}
		for _, name := range []string{"ask", "bid", "registry"} {
			s := r.Scripts[name]
			if s.Language != "PlutusV3" || !regexp.MustCompile(`^[a-f0-9]{56}$`).MatchString(s.Hash) || !regexp.MustCompile(`^(?:[a-f0-9]{2})+$`).MatchString(s.CBOR) || s.Address == "" {
				return c, errors.New("incomplete contract release")
			}
		}
		var approved map[string]*Release
		if err := json.Unmarshal(registry.ApprovedReleases, &approved); err != nil {
			return c, errors.New("embedded contract releases are invalid")
		}
		if approved[network] == nil || !reflect.DeepEqual(approved[network], &r) {
			return c, errors.New("contract release is not pinned in this reviewed backend image")
		}
		c.Public.Release = &r
	}
	for _, key := range []string{"TRUSTED_PROXY_CIDRS", "TRUSTED_FRONTEND_IP"} {
		if os.Getenv(key) != "" {
			return c, fmt.Errorf("%s is retired; ingress identity requires native Render qualification", key)
		}
	}
	// Neither non-ingesting mode constructs a chain source. Direct source
	// construction still requires its original qualification gates.
	if c.BrokerMode != BrokerStandby && c.BrokerMode != BrokerRequests {
		if err := ValidateChainSource(&c); err != nil {
			return c, err
		}
	}
	// The API requires explicit activation, then verifies release bytes, provider
	// identity and registry initialization before advertising trading.
	return c, nil
}
func env(k, fallback string) string {
	if s := strings.TrimSpace(os.Getenv(k)); s != "" {
		return s
	}
	return fallback
}
func Loopback(host string) bool { return host == "localhost" || host == "127.0.0.1" || host == "::1" }
