// Package config reads the settings of the program from environment variables.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// Config holds every setting except the database connection: pgx reads PGHOST, PGPORT, PGUSER,
// PGPASSWORD and PGDATABASE itself.
type Config struct {
	ListenAddr string
	// PublicURL is the address of the website, for example https://dataset.setrsoft.com. The
	// visitor cookie is Secure on https, and it is the one origin allowed to write from another
	// origin.
	PublicURL string
}

// required settings have no safe default. Without this check, pgx would quietly try a local
// database with the name of the current user.
var required = []string{"PGHOST", "PGUSER", "PGPASSWORD", "PGDATABASE", "PUBLIC_URL"}

// Load reads the settings through getenv, normally os.Getenv. The error names every missing setting.
func Load(getenv func(string) string) (Config, error) {
	var missing []string
	for _, name := range required {
		if strings.TrimSpace(getenv(name)) == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return Config{}, fmt.Errorf("missing settings: %s", strings.Join(missing, ", "))
	}
	publicURL, err := parsePublicURL(getenv("PUBLIC_URL"))
	if err != nil {
		return Config{}, err
	}
	return Config{ListenAddr: ListenAddr(getenv), PublicURL: publicURL}, nil
}

// parsePublicURL validates the address of the website: http or https, without a path.
func parsePublicURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("invalid PUBLIC_URL: want an http or https address without a path")
	}
	return raw, nil
}

// ListenAddr is the address the API listens on. The health check needs only this setting.
func ListenAddr(getenv func(string) string) string {
	if addr := getenv("LISTEN_ADDR"); addr != "" {
		return addr
	}
	return ":8000"
}
