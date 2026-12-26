package config

import (
	"strings"
	"testing"
)

func env(values map[string]string) func(string) string {
	return func(name string) string { return values[name] }
}

func TestLoad(t *testing.T) {
	complete := map[string]string{"PGHOST": "db", "PGUSER": "hub", "PGPASSWORD": "secret", "PGDATABASE": "hub"}

	cfg, err := Load(env(complete))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ListenAddr != ":8000" {
		t.Errorf("default ListenAddr = %q, want :8000", cfg.ListenAddr)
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
	for _, name := range []string{"PGHOST", "PGUSER", "PGDATABASE"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error %q does not name %s", err, name)
		}
	}
	if strings.Contains(err.Error(), "PGPASSWORD") || strings.Contains(err.Error(), "secret") {
		t.Errorf("error %q names a setting that is present, or shows its value", err)
	}
}
