package fallbackmail

import (
	"errors"
	"strings"
)

// Config holds SMTP credentials for the fallback mail channel.
// All fields are populated via environment variables.
type Config struct {
	Host string `env:"OPS_SITE_FALLBACK_SMTP_HOST"`
	Port int    `env:"OPS_SITE_FALLBACK_SMTP_PORT" envDefault:"587"`
	User string `env:"OPS_SITE_FALLBACK_SMTP_USER"`
	Pass string `env:"OPS_SITE_FALLBACK_SMTP_PASS"`
	From string `env:"OPS_SITE_FALLBACK_SMTP_FROM"`
	To   string `env:"OPS_SITE_FALLBACK_SMTP_TO"` // comma-separated recipients
}

// Validate returns an error if any required field is missing.
func (c Config) Validate() error {
	if c.Host == "" {
		return errors.New("OPS_SITE_FALLBACK_SMTP_HOST required")
	}
	if c.User == "" {
		return errors.New("OPS_SITE_FALLBACK_SMTP_USER required")
	}
	if c.Pass == "" {
		return errors.New("OPS_SITE_FALLBACK_SMTP_PASS required")
	}
	if c.From == "" {
		return errors.New("OPS_SITE_FALLBACK_SMTP_FROM required")
	}
	if c.To == "" {
		return errors.New("OPS_SITE_FALLBACK_SMTP_TO required")
	}
	return nil
}

// Recipients parses the comma-separated To field into a trimmed slice.
func (c Config) Recipients() []string {
	var out []string
	for _, s := range strings.Split(c.To, ",") {
		if t := strings.TrimSpace(s); t != "" {
			out = append(out, t)
		}
	}
	return out
}
