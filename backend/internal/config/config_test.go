package config

import (
	"strings"
	"testing"
)

func env(values map[string]string) func(string) string {
	return func(name string) string { return values[name] }
}

func TestLoad(t *testing.T) {
	complete := map[string]string{
		"PGHOST": "db", "PGUSER": "hub", "PGPASSWORD": "secret", "PGDATABASE": "hub",
		"PUBLIC_URL": "https://dataset.setrsoft.com",
	}

	cfg, err := Load(env(complete))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ListenAddr != ":8000" {
		t.Errorf("default ListenAddr = %q, want :8000", cfg.ListenAddr)
	}
	if cfg.PublicURL != "https://dataset.setrsoft.com" {
		t.Errorf("PublicURL = %q", cfg.PublicURL)
	}

	complete["LISTEN_ADDR"] = "127.0.0.1:9000"
	cfg, err = Load(env(complete))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ListenAddr != "127.0.0.1:9000" {
		t.Errorf("ListenAddr = %q, want 127.0.0.1:9000", cfg.ListenAddr)
	}
}

func TestLoadNamesEveryMissingSettingButNoValue(t *testing.T) {
	_, err := Load(env(map[string]string{"PGPASSWORD": "secret", "PGUSER": "  "}))
	if err == nil {
		t.Fatal("no error for missing settings")
	}
	for _, name := range []string{"PGHOST", "PGUSER", "PGDATABASE", "PUBLIC_URL"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error %q does not name %s", err, name)
		}
	}
	if strings.Contains(err.Error(), "PGPASSWORD") || strings.Contains(err.Error(), "secret") {
		t.Errorf("error %q names a setting that is present, or shows its value", err)
	}
}

func TestPublicURL(t *testing.T) {
	for _, tt := range []struct {
		name, value string
		valid       bool
	}{
		{"https", "https://dataset.setrsoft.com", true},
		{"http with port", "http://localhost:5176", true},
		{"with surrounding space", "  https://dataset.setrsoft.com  ", true},
		{"missing", "", false},
		{"no scheme", "dataset.setrsoft.com", false},
		{"other scheme", "ftp://dataset.setrsoft.com", false},
		{"no host", "https://", false},
		{"with a path", "https://dataset.setrsoft.com/holds", false},
		{"with a trailing slash", "https://dataset.setrsoft.com/", false},
		{"with a query", "https://dataset.setrsoft.com?x=1", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parsePublicURL(tt.value)
			if tt.valid && err != nil {
				t.Errorf("valid PUBLIC_URL %q rejected: %v", tt.value, err)
			}
			if !tt.valid && err == nil {
				t.Errorf("invalid PUBLIC_URL %q accepted", tt.value)
			}
		})
	}
}
