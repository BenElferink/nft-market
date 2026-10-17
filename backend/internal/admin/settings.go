package admin

import (
	"errors"
	"os"
	"strings"
)

// Settings holds the console password and JWT key. They are loaded apart from
// config.Load, on the same split as the fee authorizer, and are never logged
// or copied into an API response.
type Settings struct {
	Password  string
	JWTSecret string
}

func LoadSettings() (Settings, error) {
	password := os.Getenv("CONSOLE_PASSWORD")
	secret := os.Getenv("CONSOLE_JWT_SECRET")
	if password == "" {
		return Settings{}, errors.New("CONSOLE_PASSWORD is required")
	}
	if strings.ContainsAny(password, "\r\n") || len(password) > 256 {
		return Settings{}, errors.New("CONSOLE_PASSWORD is invalid")
	}
	if secret == "" {
		return Settings{}, errors.New("CONSOLE_JWT_SECRET is required")
	}
	if strings.ContainsAny(secret, "\r\n") || len(secret) < 32 || len(secret) > 512 {
		return Settings{}, errors.New("CONSOLE_JWT_SECRET is invalid")
	}
	return Settings{Password: password, JWTSecret: secret}, nil
}
