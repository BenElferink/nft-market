package store

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/netip"
	"regexp"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/jackc/pgx/v5/pgxpool"
)

var renderDatabaseHostname = regexp.MustCompile(`^dpg-[a-z0-9]+(?:-[a-z0-9]+)*$`)

func configureRenderDatabaseTLS(pc *pgxpool.Config, c config.Config) error {
	host := pc.ConnConfig.Host
	if c.Runtime.Platform != config.RuntimeRender || !renderDatabaseHostname.MatchString(host) || c.DatabaseServerName != host || c.DatabaseCA != "" || pc.ConnConfig.Port != 5432 {
		return errors.New("Render private TLS requires the exact configured internal database host and port")
	}
	// Render's internal endpoint uses self-signed certificates without a supported
	// verification chain. This explicit mode implements the approved private-network
	// trust boundary, not authenticated server TLS. TLS is mandatory; no fallbacks.
	pc.ConnConfig.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, ServerName: host, InsecureSkipVerify: true}
	pc.ConnConfig.Fallbacks = nil
	pc.ConnConfig.LookupFunc = privateDatabaseLookup(host, net.DefaultResolver.LookupNetIP)
	return nil
}

func privateDatabaseLookup(expected string, lookup func(context.Context, string, string) ([]netip.Addr, error)) func(context.Context, string) ([]string, error) {
	return func(ctx context.Context, host string) ([]string, error) {
		if host != expected {
			return nil, errors.New("database DNS target differs from configured private host")
		}
		addresses, err := lookup(ctx, "ip", host)
		if err != nil || len(addresses) == 0 || len(addresses) > 8 {
			return nil, errors.New("private database DNS unavailable")
		}
		result := make([]string, 0, len(addresses))
		for _, ip := range addresses {
			if !ip.IsValid() || !ip.IsPrivate() || ip.Is4In6() {
				return nil, errors.New("database DNS returned a non-private address")
			}
			result = append(result, ip.String())
		}
		return result, nil
	}
}
