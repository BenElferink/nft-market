package config

import (
	"errors"
	"net"
	"net/netip"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// ListenAddress retains explicit legacy LISTEN bindings. PORT selects the
// ingress wildcard; a simultaneous binding must identify the same wildcard/port.
func ListenAddress(port, listen, fallback string) (string, error) {
	if port != "" && strings.TrimSpace(port) != port {
		return "", errors.New("PORT must be a decimal TCP port")
	}
	if listen != "" && strings.TrimSpace(listen) != listen {
		return "", errors.New("LISTEN must be a TCP host:port binding")
	}
	parsePort := func(raw string) (string, error) {
		if !regexp.MustCompile(`^[0-9]{1,5}$`).MatchString(raw) {
			return "", errors.New("invalid TCP port")
		}
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 65535 {
			return "", errors.New("invalid TCP port")
		}
		return strconv.Itoa(n), nil
	}
	var requested string
	if port != "" {
		var err error
		requested, err = parsePort(port)
		if err != nil {
			return "", errors.New("PORT must be between 1 and 65535")
		}
	}
	if listen == "" {
		if requested != "" {
			return net.JoinHostPort("0.0.0.0", requested), nil
		}
		listen = fallback
	}
	host, raw, err := net.SplitHostPort(listen)
	if err != nil {
		return "", errors.New("LISTEN must be a TCP host:port binding")
	}
	bound, err := parsePort(raw)
	if err != nil {
		return "", errors.New("LISTEN has an invalid TCP port")
	}
	if host != "" {
		if _, err = netip.ParseAddr(host); err != nil && (host != "localhost" && !regexp.MustCompile(`^[a-zA-Z0-9](?:[a-zA-Z0-9.-]{0,251}[a-zA-Z0-9])?$`).MatchString(host)) {
			return "", errors.New("LISTEN has an invalid host")
		}
	}
	if requested != "" {
		if requested != bound || (host != "" && host != "0.0.0.0") {
			return "", errors.New("PORT and LISTEN must select the same ingress wildcard and port")
		}
		return net.JoinHostPort("0.0.0.0", requested), nil
	}
	return net.JoinHostPort(host, bound), nil
}

func loadListen(fallback string) (string, error) {
	return ListenAddress(os.Getenv("PORT"), os.Getenv("LISTEN"), fallback)
}
