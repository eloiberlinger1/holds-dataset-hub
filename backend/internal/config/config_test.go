package config

import (
	"slices"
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
	if cfg.HuggingFace != nil || cfg.Google != nil {
		t.Error("no OAuth credentials set: providers should be nil")
	}
	if cfg.PublishToken != "" {
		t.Error("no publish token set: PublishToken should be empty")
	}

	complete["HF_PUBLISH_TOKEN"] = "  hf-token  "
	cfg, err = Load(env(complete))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.PublishToken != "hf-token" {
		t.Errorf("PublishToken = %q, want hf-token (trimmed)", cfg.PublishToken)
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

func TestLoadOAuthCredentials(t *testing.T) {
	base := map[string]string{
		"PGHOST": "db", "PGUSER": "hub", "PGPASSWORD": "secret", "PGDATABASE": "hub",
		"PUBLIC_URL": "https://dataset.setrsoft.com",
	}

	// Both providers set.
	withBoth := map[string]string{}
	for k, v := range base {
		withBoth[k] = v
	}
	withBoth["HF_OAUTH_CLIENT_ID"] = "hf-id"
	withBoth["HF_OAUTH_CLIENT_SECRET"] = "hf-secret"
	withBoth["GOOGLE_OAUTH_CLIENT_ID"] = "google-id"
	withBoth["GOOGLE_OAUTH_CLIENT_SECRET"] = "google-secret"
	cfg, err := Load(env(withBoth))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.HuggingFace == nil || cfg.HuggingFace.ClientID != "hf-id" || cfg.HuggingFace.ClientSecret != "hf-secret" {
		t.Errorf("HuggingFace = %+v", cfg.HuggingFace)
	}
	if cfg.Google == nil || cfg.Google.ClientID != "google-id" || cfg.Google.ClientSecret != "google-secret" {
		t.Errorf("Google = %+v", cfg.Google)
	}

	// Only Hugging Face set.
	withHF := map[string]string{}
	for k, v := range base {
		withHF[k] = v
	}
	withHF["HF_OAUTH_CLIENT_ID"] = "hf-id"
	withHF["HF_OAUTH_CLIENT_SECRET"] = "hf-secret"
	cfg, err = Load(env(withHF))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.HuggingFace == nil {
		t.Error("HuggingFace should be set")
	}
	if cfg.Google != nil {
		t.Error("Google should be nil")
	}
}

func TestLoadOAuthPartialIsError(t *testing.T) {
	base := map[string]string{
		"PGHOST": "db", "PGUSER": "hub", "PGPASSWORD": "secret", "PGDATABASE": "hub",
		"PUBLIC_URL": "https://dataset.setrsoft.com",
	}

	for _, tt := range []struct {
		name  string
		set   map[string]string
		error string
	}{
		{"HF id only", map[string]string{"HF_OAUTH_CLIENT_ID": "id"}, "HF_OAUTH_CLIENT_ID and HF_OAUTH_CLIENT_SECRET"},
		{"HF secret only", map[string]string{"HF_OAUTH_CLIENT_SECRET": "secret"}, "HF_OAUTH_CLIENT_ID and HF_OAUTH_CLIENT_SECRET"},
		{"Google id only", map[string]string{"GOOGLE_OAUTH_CLIENT_ID": "id"}, "GOOGLE_OAUTH_CLIENT_ID and GOOGLE_OAUTH_CLIENT_SECRET"},
		{"Google secret only", map[string]string{"GOOGLE_OAUTH_CLIENT_SECRET": "secret"}, "GOOGLE_OAUTH_CLIENT_ID and GOOGLE_OAUTH_CLIENT_SECRET"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			values := map[string]string{}
			for k, v := range base {
				values[k] = v
			}
			for k, v := range tt.set {
				values[k] = v
			}
			_, err := Load(env(values))
			if err == nil {
				t.Fatal("no error for partial OAuth credentials")
			}
			if !strings.Contains(err.Error(), tt.error) {
				t.Errorf("error %q does not contain %q", err, tt.error)
			}
		})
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

func TestMaintainers(t *testing.T) {
	const a, b = "0123456789abcdef01234567", "fedcba9876543210fedcba98"
	for _, tt := range []struct {
		name, value string
		want        []string
		wantErr     bool
	}{
		{"not set", " ", nil, false},
		{"two", a + ", " + b, []string{a, b}, false},
		{"too short", "abc", nil, true},
		{"too long", a + "0", nil, true},
		{"a name", "some-user-name-of-24-char", nil, true},
		{"empty entry", a + ",", nil, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseMaintainers(tt.value)
			if (err != nil) != tt.wantErr || !slices.Equal(got, tt.want) {
				t.Errorf("got %v, %v", got, err)
			}
		})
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
