// Package config reads the settings of the program from environment variables.
package config

import (
	"fmt"
	"strings"
)

// Config holds every setting except the database connection: pgx reads PGHOST, PGPORT, PGUSER,
// PGPASSWORD and PGDATABASE itself.
type Config struct {
	ListenAddr string
}

// required settings have no safe default. Without this check, pgx would quietly try a local
// database with the name of the current user.
var required = []string{"PGHOST", "PGUSER", "PGPASSWORD", "PGDATABASE"}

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
	return Config{ListenAddr: ListenAddr(getenv)}, nil
}

// ListenAddr is the address the API listens on. The health check needs only this setting.
func ListenAddr(getenv func(string) string) string {
	if addr := getenv("LISTEN_ADDR"); addr != "" {
		return addr
	}
	return ":8000"
}
