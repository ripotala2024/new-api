package secret

import "errors"

var (
	ErrSecretDecryptFailed = errors.New("secret: decrypt failed")
	ErrSecretNotFound      = errors.New("secret: not found")
	ErrSecretKeyMissing    = errors.New("secret: master key missing (OPS_SITE_SECRET_KEY)")
	ErrSecretKeyTooShort   = errors.New("secret: master key < 32 bytes")
	ErrSecretDevKeyInProd  = errors.New("secret: dev-prefixed key forbidden in prod mode")
)
