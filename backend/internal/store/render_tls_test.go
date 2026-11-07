package store

import (
	"context"
	"crypto/tls"
	"net/netip"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/config"
)

func TestRenderPrivateTLSIsExplicitBoundedAndNeverPlaintext(t *testing.T) {
	c := config.Config{DatabaseURL: "postgres://aggro_api:synthetic@dpg-example-a/aggro", DatabaseServerName: "dpg-example-a", Runtime: config.DatabaseRuntime{Platform: config.RuntimeRender, Mode: config.DatabaseRenderTLS, Workload: "api"}}
	pc, err := databasePoolConfig(c)
	if err != nil {
		t.Fatal(err)
	}
	if pc.ConnConfig.TLSConfig == nil || pc.ConnConfig.TLSConfig.MinVersion < tls.VersionTLS12 || !pc.ConnConfig.TLSConfig.InsecureSkipVerify || len(pc.ConnConfig.Fallbacks) != 0 {
		t.Fatal("private TLS contract changed")
	}
	path := pc.ConnConfig.RuntimeParams["search_path"]
	if strings.Contains(path, "public") || !strings.HasPrefix(path, "pg_catalog,") || !strings.HasSuffix(path, ",pg_temp") {
		t.Fatal("unsafe search path", path)
	}
	for _, mutate := range []func(*config.Config){
		func(c *config.Config) { c.DatabaseServerName = "other" },
		func(c *config.Config) {
			c.DatabaseURL = "postgres://aggro_api:synthetic@public.example/aggro"
			c.DatabaseServerName = "public.example"
		},
		func(c *config.Config) { c.DatabaseURL = "postgres://aggro_api:synthetic@dpg-example-a:9999/aggro" },
		func(c *config.Config) { c.DatabaseURL += "?sslmode=disable" },
		func(c *config.Config) { c.DatabaseCA = "ca.pem" },
		func(c *config.Config) { c.Runtime.Platform = "legacy" },
	} {
		copy := c
		mutate(&copy)
		if _, err := databasePoolConfig(copy); err == nil {
			t.Fatal("unsafe private TLS config accepted")
		}
	}
}

func TestPrivateDatabaseDNSRejectsMixedPublicAndWrongTarget(t *testing.T) {
	for _, tc := range []struct {
		ips  []string
		host string
		want bool
	}{
		{[]string{"10.1.2.3"}, "dpg-example-a", true},
		{[]string{"10.1.2.3", "8.8.8.8"}, "dpg-example-a", false},
		{[]string{"127.0.0.1"}, "dpg-example-a", false},
		{[]string{"169.254.169.254"}, "dpg-example-a", false},
		{[]string{"::ffff:10.1.2.3"}, "dpg-example-a", false},
		{nil, "dpg-example-a", false},
		{[]string{"10.1.2.3"}, "other", false},
	} {
		lookup := privateDatabaseLookup("dpg-example-a", func(context.Context, string, string) ([]netip.Addr, error) {
			var out []netip.Addr
			for _, s := range tc.ips {
				out = append(out, netip.MustParseAddr(s))
			}
			return out, nil
		})
		_, err := lookup(context.Background(), tc.host)
		if (err == nil) != tc.want {
			t.Fatalf("%v %s: %v", tc.ips, tc.host, err)
		}
	}
}
