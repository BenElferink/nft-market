package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOfflinePlanBindsOnlyFixedSelectedFixtures(t *testing.T) {
	for _, fixture := range []string{"smoke", "volume", "skewed", "mixed"} {
		t.Run(fixture, func(t *testing.T) {
			out := t.TempDir()
			os.Chmod(out, 0700)
			var stdout, stderr bytes.Buffer
			if run(context.Background(), []string{"-mode", "plan", "-out", out, "-fixture", fixture}, "secret-database-never-read", &stdout, &stderr) != 0 || stderr.Len() != 0 {
				t.Fatal("offline selected plan failed")
			}
			raw, err := os.ReadFile(filepath.Join(out, "profile-evidence.json"))
			var evidence struct {
				Fixture    string `json:"localFixtureName"`
				Executed   bool   `json:"localSmokeExecuted"`
				Controller any    `json:"controllerPublication"`
				Plan       struct {
					Limits struct {
						Requests int `json:"requests"`
						Total    int `json:"totalSeconds"`
					} `json:"localSmokeLimits"`
				} `json:"plan"`
			}
			if err != nil || json.Unmarshal(raw, &evidence) != nil || evidence.Fixture != fixture || evidence.Executed || evidence.Controller != nil || strings.Contains(string(raw), "secret-database-never-read") {
				t.Fatal("selected plan lost local/disarmed boundary")
			}
			wantRequests, wantTotal := 160, 85
			if fixture != "smoke" {
				wantRequests, wantTotal = 320, 175
			}
			if fixture == "mixed" {
				wantRequests, wantTotal = 512, 205
			}
			if evidence.Plan.Limits.Requests != wantRequests || evidence.Plan.Limits.Total != wantTotal {
				t.Fatal("selected plan published default limits")
			}
		})
	}
}

func TestCLIRejectsUnknownOrUnboundedParametersWithoutEcho(t *testing.T) {
	for _, args := range [][]string{
		{"-mode", "provider-secret-sentinel"},
		{"-fixture", "provider-secret-sentinel"},
		{"-rows", "provider-secret-sentinel"},
		{"-fixture"},
		{"provider-secret-sentinel"},
		{"-mode", "smoke", "-fixture", "4096"},
	} {
		out := t.TempDir()
		os.Chmod(out, 0700)
		args = append(args, "-out", out)
		var stdout, stderr bytes.Buffer
		if code := run(context.Background(), args, "secret-database-never-read", &stdout, &stderr); code != 2 || stdout.Len() != 0 || strings.Contains(stderr.String(), "provider-secret-sentinel") || strings.Contains(stderr.String(), "secret-database-never-read") {
			t.Fatal("invalid CLI reached work or echoed caller input")
		}
	}
}
