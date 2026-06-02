package secret

import (
	"errors"
	"strings"
	"testing"
)

func TestValidateMasterKey_Missing(t *testing.T) {
	err := ValidateMasterKey("dev", "")
	if !errors.Is(err, ErrSecretKeyMissing) {
		t.Fatalf("want ErrSecretKeyMissing, got: %v", err)
	}
}

func TestValidateMasterKey_TooShort(t *testing.T) {
	err := ValidateMasterKey("dev", strings.Repeat("a", 16))
	if !errors.Is(err, ErrSecretKeyTooShort) {
		t.Fatalf("want ErrSecretKeyTooShort, got: %v", err)
	}
}

func TestValidateMasterKey_DevPrefixInProd(t *testing.T) {
	err := ValidateMasterKey("prod", "dev-"+strings.Repeat("a", 30))
	if !errors.Is(err, ErrSecretDevKeyInProd) {
		t.Fatalf("want ErrSecretDevKeyInProd, got: %v", err)
	}
}

func TestValidateMasterKey_OK(t *testing.T) {
	if err := ValidateMasterKey("prod", strings.Repeat("a", 32)); err != nil {
		t.Fatalf("want nil, got: %v", err)
	}
	if err := ValidateMasterKey("dev", "dev-"+strings.Repeat("a", 30)); err != nil {
		t.Fatalf("dev mode dev- prefix should pass: %v", err)
	}
}
