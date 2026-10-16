package config

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMediaDeliveryOptionalValidatedAndPrivate(t *testing.T) {
	cleanEnv(t)
	c, err := Load()
	if err != nil || c.MediaDeliveryProvider != "" || len(c.Public.MediaGateways) != 1 {
		t.Fatal(c.Public, err)
	}
	t.Setenv("MEDIA_DELIVERY_PROVIDER", "wsrv")
	t.Setenv("MEDIA_GATEWAYS", `["https://gateway.pinata.cloud/ipfs/","https://validated.example/ipfs/"]`)
	c, err = Load()
	if err != nil || c.MediaDeliveryProvider != "wsrv" || len(c.Public.MediaGateways) != 2 {
		t.Fatal(c.Public, err)
	}
	b, _ := json.Marshal(c.Public)
	if strings.Contains(string(b), "wsrv") {
		t.Fatal("internal provider setting leaked", string(b))
	}
}

func TestMediaDeliveryRejectsInvalidProviderAndObsoleteSettings(t *testing.T) {
	for _, provider := range []string{"WSRV", " wsrv", "wsrv ", "other", "https://images.example"} {
		t.Run(provider, func(t *testing.T) {
			cleanEnv(t)
			t.Setenv("MEDIA_DELIVERY_PROVIDER", provider)
			if _, err := Load(); err == nil || !strings.Contains(err.Error(), "MEDIA_DELIVERY_PROVIDER") {
				t.Fatal("invalid provider accepted", err)
			}
		})
	}
	for _, key := range []string{"MEDIA_DELIVERY_ORIGIN", "MEDIA_DELIVERY_KEY_ID", "MEDIA_DELIVERY_SIGNING_KEY"} {
		for _, provider := range []string{"", "wsrv"} {
			t.Run(key+provider, func(t *testing.T) {
				cleanEnv(t)
				t.Setenv("MEDIA_DELIVERY_PROVIDER", provider)
				t.Setenv(key, "obsolete-value")
				if _, err := Load(); err == nil || !strings.Contains(err.Error(), "obsolete") || strings.Contains(err.Error(), "obsolete-value") {
					t.Fatal("obsolete setting accepted or disclosed", err)
				}
			})
		}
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
}
