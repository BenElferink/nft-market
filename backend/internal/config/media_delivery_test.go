package config

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func TestMediaDeliveryOptionalValidatedAndPrivate(t *testing.T) {
	cleanEnv(t)
	c, err := Load()
	if err != nil || c.MediaDeliveryOrigin != "" || len(c.Public.MediaGateways) != 1 {
		t.Fatal(c.Public, err)
	}
	t.Setenv("MEDIA_DELIVERY_ORIGIN", "https://images.example")
	if _, err = Load(); err == nil {
		t.Fatal("partial signing configuration accepted")
	}
	t.Setenv("MEDIA_DELIVERY_KEY_ID", "release-1")
	t.Setenv("MEDIA_DELIVERY_SIGNING_KEY", base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("secret", 8))))
	c, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MEDIA_GATEWAYS", `["https://gateway.pinata.cloud/ipfs/","https://validated.example/ipfs/"]`)
	c, err = Load()
	if err != nil || len(c.Public.MediaGateways) != 2 {
		t.Fatal("validated gateway list was not published", c.Public.MediaGateways, err)
	}
	b, _ := json.Marshal(c.Public)
	if strings.Contains(string(b), "secret") || strings.Contains(string(b), "release-1") || strings.Contains(string(b), "images.example") {
		t.Fatal("signing configuration leaked", string(b))
	}
}

func TestMediaDeliveryRejectsUnsafeConfiguration(t *testing.T) {
	for _, raw := range []string{`null`, `[]`, `["http://gateway.example/ipfs/"]`, `["https://u:p@gateway.example/ipfs/"]`, `["https://gateway.example/ipfs/?token=x"]`, `["https://gateway.example/ipfs/#x"]`, `["https://gateway.example/anything/"]`, `["https://gateway.example/ipfs/","https://gateway.example/ipfs/"]`} {
		t.Run(raw, func(t *testing.T) {
			cleanEnv(t)
			t.Setenv("MEDIA_GATEWAYS", raw)
			if _, err := Load(); err == nil {
				t.Fatal("unsafe gateway configuration accepted")
			}
		})
	}
	for _, entry := range []struct{ key, value string }{{"MEDIA_DELIVERY_ORIGIN", "http://images.example"}, {"MEDIA_DELIVERY_ORIGIN", "https://images.example/"}, {"MEDIA_DELIVERY_ORIGIN", "https://u:p@images.example"}, {"MEDIA_DELIVERY_KEY_ID", "bad kid"}, {"MEDIA_DELIVERY_SIGNING_KEY", "short"}} {
		t.Run(entry.key+entry.value, func(t *testing.T) {
			cleanEnv(t)
			t.Setenv("MEDIA_DELIVERY_ORIGIN", "https://images.example")
			t.Setenv("MEDIA_DELIVERY_KEY_ID", "key1")
			t.Setenv("MEDIA_DELIVERY_SIGNING_KEY", base64.RawURLEncoding.EncodeToString(make([]byte, 32)))
			t.Setenv(entry.key, entry.value)
			if _, err := Load(); err == nil {
				t.Fatal("unsafe signing configuration accepted")
			}
		})
	}
}
