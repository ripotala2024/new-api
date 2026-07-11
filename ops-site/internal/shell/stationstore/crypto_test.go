package stationstore

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCipher_RoundTrip(t *testing.T) {
	c, err := newCipher([]byte("0123456789abcdef0123456789abcdef"))
	require.NoError(t, err)
	ct, nonce, err := c.seal("sk-secret-token")
	require.NoError(t, err)
	require.NotEmpty(t, ct)
	require.Len(t, nonce, 12)
	got, err := c.open(ct, nonce)
	require.NoError(t, err)
	assert.Equal(t, "sk-secret-token", got)
}

func TestCipher_ShortKeyRejected(t *testing.T) {
	_, err := newCipher([]byte("tooshort"))
	require.Error(t, err)
}

func TestCipher_TamperedFails(t *testing.T) {
	c, err := newCipher([]byte("0123456789abcdef0123456789abcdef"))
	require.NoError(t, err)
	ct, nonce, err := c.seal("sk-x")
	require.NoError(t, err)
	ct[0] ^= 0xff // 篡改密文
	_, err = c.open(ct, nonce)
	require.Error(t, err)
}
