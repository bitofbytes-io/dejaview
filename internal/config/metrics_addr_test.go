package config

import (
	"os"
	"strings"
	"testing"
)

func TestMetricsAddrValidation(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("METRICS_ADDR_FILE", "")
	for _, tc := range []struct {
		addr, want string
		invalid    bool
	}{
		{"", ":9464", false}, {" off ", "", false}, {"OFF", "", false}, {" OfF ", "", false},
		{":0", ":0", false}, {":65535", ":65535", false}, {" 127.0.0.1:9464 ", "127.0.0.1:9464", false},
		{"[::1]:9464", "[::1]:9464", false}, {"unresolved.invalid:9464", "unresolved.invalid:9464", false},
		{"bad/path:9464", "bad/path:9464", false},
		{" ", ":9464", false}, {"9464", "", true}, {"localhost", "", true}, {"::1:9464", "", true},
		{"localhost:", "", true}, {":http", "", true}, {":-1", "", true}, {":+1", "", true},
		{":65536", "", true}, {":999999999999999999999999999", "", true}, {"[::1:9464", "", true},
	} {
		t.Run(tc.addr, func(t *testing.T) {
			t.Setenv("METRICS_ADDR", tc.addr)
			cfg, err := Load()
			if tc.invalid {
				if err == nil || !strings.Contains(err.Error(), "METRICS_ADDR") {
					t.Fatalf("invalid address accepted: %v", err)
				}
			} else if err != nil || cfg.MetricsAddr != tc.want {
				t.Fatalf("address=%q cfg=%v err=%v", tc.addr, cfg, err)
			}
		})
	}
}

func TestMetricsAddrUnset(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("METRICS_ADDR_FILE", "")
	t.Setenv("METRICS_ADDR", "")
	if err := os.Unsetenv("METRICS_ADDR"); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load()
	if err != nil || cfg.MetricsAddr != ":9464" {
		t.Fatalf("unset metrics address: cfg=%v err=%v", cfg, err)
	}
}
