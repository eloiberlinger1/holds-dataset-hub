// Package config reads the settings of the program from environment variables.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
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
	// HuggingFace and Google are the OAuth credentials of the login providers. A provider is
	// offered only when both its values are set.
	HuggingFace *OAuthCredentials
	Google      *OAuthCredentials
	// Maintainers are the Hugging Face user IDs of the people who confirm identifications.
	Maintainers []string
	// PublishToken is the Hugging Face token allowed to write to the dataset. Empty means
	// publishing is off and nothing is ever written.
	PublishToken string
}

// OAuthCredentials are the client ID and secret of one OAuth provider.
type OAuthCredentials struct {
	ClientID     string
	ClientSecret string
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
	huggingFace, err := oauthCredentials(getenv, "HF_OAUTH_CLIENT_ID", "HF_OAUTH_CLIENT_SECRET")
	if err != nil {
		return Config{}, err
	}
	google, err := oauthCredentials(getenv, "GOOGLE_OAUTH_CLIENT_ID", "GOOGLE_OAUTH_CLIENT_SECRET")
	if err != nil {
		return Config{}, err
	}
	maintainers, err := parseMaintainers(getenv("MAINTAINERS"))
	if err != nil {
		return Config{}, err
	}
	return Config{
		ListenAddr:   ListenAddr(getenv),
		PublicURL:    publicURL,
		HuggingFace:  huggingFace,
		Google:       google,
		Maintainers:  maintainers,
		PublishToken: strings.TrimSpace(getenv("HF_PUBLISH_TOKEN")),
	}, nil
}

var huggingFaceUserID = regexp.MustCompile(`^[0-9a-f]{24}$`)

// parseMaintainers reads user IDs separated by commas. They are IDs, not names: a name can be given up and
// taken by someone else.
func parseMaintainers(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	ids := strings.Split(raw, ",")
	for i, id := range ids {
		ids[i] = strings.TrimSpace(id)
		if !huggingFaceUserID.MatchString(ids[i]) {
			return nil, fmt.Errorf("invalid MAINTAINERS entry %q: want a Hugging Face user ID, 24 characters 0-9 and a-f", ids[i])
		}
	}
	return ids, nil
}

// oauthCredentials reads the client ID and secret of one provider. Both must be set or neither:
// a provider with only one of them is a configuration error.
func oauthCredentials(getenv func(string) string, idName, secretName string) (*OAuthCredentials, error) {
	id, secret := strings.TrimSpace(getenv(idName)), strings.TrimSpace(getenv(secretName))
	if id == "" && secret == "" {
		return nil, nil
	}
	if id == "" || secret == "" {
		return nil, fmt.Errorf("%s and %s must be set together", idName, secretName)
	}
	return &OAuthCredentials{ClientID: id, ClientSecret: secret}, nil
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
