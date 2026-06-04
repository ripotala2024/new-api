package urlvalidator

import (
	"errors"
	"net/url"
	"strings"
)

var (
	ErrEmpty      = errors.New("url is empty")
	ErrBadScheme  = errors.New("url scheme must be http or https")
	ErrEmptyHost  = errors.New("url host is empty")
	ErrParseError = errors.New("url parse error")
)

func Validate(raw string) error {
	if strings.TrimSpace(raw) == "" {
		return ErrEmpty
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ErrParseError
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return ErrBadScheme
	}
	if u.Host == "" {
		return ErrEmptyHost
	}
	return nil
}
