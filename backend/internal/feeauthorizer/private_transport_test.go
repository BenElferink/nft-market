package feeauthorizer

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"testing"
	"time"
)

func TestPrivateAuthorizerRouteRefusesPublicMixedMissingAndAlternateTargets(t *testing.T) {
	for _, values := range [][]string{nil, {"203.0.113.1"}, {"199.36.153.8", "203.0.113.1"}, {"::1"}, {"::ffff:199.36.153.8"}, {"199.36.153.8", "199.36.153.8"}, {"199.36.153.8", "199.36.153.9", "199.36.153.10", "199.36.153.11", "199.36.153.12"}} {
		t.Run(stringList(values), func(t *testing.T) {
			calls := 0
			deps := clientDependencies{lookupIP: func(context.Context, string, string) ([]netip.Addr, error) {
				var out []netip.Addr
				for _, value := range values {
					out = append(out, netip.MustParseAddr(value))
				}
				return out, nil
			}, dial: func(context.Context, string, string) (net.Conn, error) {
				calls++
				return nil, errors.New("unexpected network")
			}}
			if connection, err := privateAuthorizerDial("authorizer.run.app", deps)(context.Background(), "tcp", "authorizer.run.app:443"); err == nil || connection != nil || calls != 0 {
				t.Fatal("unqualified DNS answer reached a peer", err, calls)
			}
		})
	}
	for _, target := range []string{"public.run.app:443", "authorizer.run.app:80", "199.36.153.8:443"} {
		deps := clientDependencies{lookupIP: func(context.Context, string, string) ([]netip.Addr, error) {
			t.Error("alternate target reached DNS")
			return nil, nil
		}}
		if _, err := privateAuthorizerDial("authorizer.run.app", deps)(context.Background(), "tcp", target); err == nil {
			t.Fatal("alternate network target accepted", target)
		}
	}
}
func stringList(in []string) string {
	out := ""
	for _, s := range in {
		out += s + ","
	}
	if out == "" {
		out = "no-address"
	}
	return out
}
func TestPrivateAuthorizerDialsOnlyValidatedLiteralAddressesWithinDeadline(t *testing.T) {
	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()
	calls := []string{}
	deps := clientDependencies{lookupIP: func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("199.36.153.8"), netip.MustParseAddr("199.36.153.9")}, nil
	}, dial: func(_ context.Context, network, address string) (net.Conn, error) {
		calls = append(calls, address)
		if network != "tcp" {
			t.Error("different transport selected")
		}
		if len(calls) == 1 {
			return nil, errors.New("private route refused")
		}
		return left, nil
	}}
	peer, err := privateAuthorizerDial("authorizer.run.app", deps)(context.Background(), "tcp", "authorizer.run.app:443")
	if err != nil || peer != left || len(calls) != 2 || calls[0] != "199.36.153.8:443" || calls[1] != "199.36.153.9:443" {
		t.Fatal("private route used a DNS name or alternate fallback", err, calls)
	}
	deps.dial = func(ctx context.Context, _, _ string) (net.Conn, error) { <-ctx.Done(); return nil, ctx.Err() }
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err = privateAuthorizerDial("authorizer.run.app", deps)(ctx, "tcp", "authorizer.run.app:443"); err == nil || time.Since(start) > time.Second {
		t.Fatal("lost private route erased the caller deadline", err)
	}
	deps.lookupIP = func(context.Context, string, string) ([]netip.Addr, error) {
		return nil, errors.New("DNS route absent")
	}
	deps.dial = func(context.Context, string, string) (net.Conn, error) {
		t.Error("failed DNS used fallback network")
		return nil, nil
	}
	if _, err = privateAuthorizerDial("authorizer.run.app", deps)(context.Background(), "tcp", "authorizer.run.app:443"); err == nil {
		t.Fatal("missing private DNS fell back")
	}
}
