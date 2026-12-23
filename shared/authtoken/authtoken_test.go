package authtoken

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const userID = "7dc92d84-1950-43d6-b676-debacf84d830"

func newKeyPair(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)

	return pub, priv
}

// signRaw signs arbitrary claims with any method, for building tokens that
// Sign would never produce. kid is put in the header as given; nil omits it.
func signRaw(t *testing.T, method jwt.SigningMethod, key, kid any, claims jwt.RegisteredClaims) string {
	t.Helper()

	unsigned := jwt.NewWithClaims(method, claims)
	if kid != nil {
		unsigned.Header[keyIDHeader] = kid
	}

	token, err := unsigned.SignedString(key)
	require.NoError(t, err)

	return token
}

func validClaims() jwt.RegisteredClaims {
	return jwt.RegisteredClaims{
		Issuer:    Issuer,
		Subject:   userID,
		Audience:  jwt.ClaimStrings{Audience},
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Minute)),
	}
}

func TestSignThenVerify(t *testing.T) {
	pub, priv := newKeyPair(t)

	token, expiresAt, err := Sign(priv, userID, 15*time.Minute)
	require.NoError(t, err)

	claims, err := Verify(NewKeySet(pub), token)
	require.NoError(t, err)
	assert.Equal(t, userID, claims.UserID)
	assert.True(t, expiresAt.Equal(claims.ExpiresAt))
	assert.WithinDuration(t, time.Now().Add(15*time.Minute), claims.ExpiresAt, 2*time.Second)
}

func TestVerifyRejects(t *testing.T) {
	pub, priv := newKeyPair(t)
	otherPub, otherPriv := newKeyPair(t)
	keys := NewKeySet(pub)
	kid := keyID(pub)

	expired := validClaims()
	expired.ExpiresAt = jwt.NewNumericDate(time.Now().Add(-time.Minute))
	wrongIssuer := validClaims()
	wrongIssuer.Issuer = "someone-else"
	wrongAudience := validClaims()
	wrongAudience.Audience = jwt.ClaimStrings{"other-api"}
	noExpiry := validClaims()
	noExpiry.ExpiresAt = nil
	badSubject := validClaims()
	badSubject.Subject = "admin"

	valid := signRaw(t, jwt.SigningMethodEdDSA, priv, kid, validClaims())
	// Proves the kid signRaw sets is accepted, so each case below fails for
	// the reason its name says.
	_, err := Verify(keys, valid)
	require.NoError(t, err)

	parts := strings.Split(valid, ".")

	tests := []struct {
		name  string
		token string
	}{
		{"Expired", signRaw(t, jwt.SigningMethodEdDSA, priv, kid, expired)},
		{"SignedWithAnotherKey", signRaw(t, jwt.SigningMethodEdDSA, otherPriv, keyID(otherPub), validClaims())},
		{"KidNamesATrustedKeyButAnotherSigned", signRaw(t, jwt.SigningMethodEdDSA, otherPriv, kid, validClaims())},
		{"MissingKid", signRaw(t, jwt.SigningMethodEdDSA, priv, nil, validClaims())},
		{"UnknownKid", signRaw(t, jwt.SigningMethodEdDSA, priv, "nope", validClaims())},
		{"NonStringKid", signRaw(t, jwt.SigningMethodEdDSA, priv, 1, validClaims())},
		{"EmptyKid", signRaw(t, jwt.SigningMethodEdDSA, priv, "", validClaims())},
		{"VeryLongKid", signRaw(t, jwt.SigningMethodEdDSA, priv, strings.Repeat("k", 1<<16), validClaims())},
		{"ArrayKid", signRaw(t, jwt.SigningMethodEdDSA, priv, []string{kid}, validClaims())},
		{"WrongIssuer", signRaw(t, jwt.SigningMethodEdDSA, priv, kid, wrongIssuer)},
		{"WrongAudience", signRaw(t, jwt.SigningMethodEdDSA, priv, kid, wrongAudience)},
		{"NoExpiry", signRaw(t, jwt.SigningMethodEdDSA, priv, kid, noExpiry)},
		{"SubjectNotAUserID", signRaw(t, jwt.SigningMethodEdDSA, priv, kid, badSubject)},
		// "alg: none" carries no signature at all.
		{"AlgNone", signRaw(t, jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType, kid, validClaims())},
		// Algorithm confusion: an attacker HMAC-signs with the (public) key bytes as the secret.
		{"HS256WithPublicKeyAsSecret", signRaw(t, jwt.SigningMethodHS256, []byte(pub), kid, validClaims())},
		// Payload swapped after signing: signature no longer matches.
		{"TamperedPayload", parts[0] + "." + strings.Split(signRaw(t, jwt.SigningMethodEdDSA, priv, kid, badSubject), ".")[1] + "." + parts[2]},
		{"Garbage", "not.a.jwt"},
		{"Empty", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Verify(keys, tt.token)
			assert.ErrorIs(t, err, ErrInvalidToken)
		})
	}
}

func TestVerifyAcrossAKeyRotation(t *testing.T) {
	oldPub, oldPriv := newKeyPair(t)
	newPub, newPriv := newKeyPair(t)

	oldToken, _, err := Sign(oldPriv, userID, time.Minute)
	require.NoError(t, err)
	newToken, _, err := Sign(newPriv, userID, time.Minute)
	require.NoError(t, err)

	both := NewKeySet(oldPub, newPub)
	for _, token := range []string{oldToken, newToken} {
		_, err = Verify(both, token)
		require.NoError(t, err)
	}

	rotated := NewKeySet(newPub)
	_, err = Verify(rotated, oldToken)
	require.ErrorIs(t, err, ErrInvalidToken)
	_, err = Verify(rotated, newToken)
	assert.NoError(t, err)
}

func publicPEM(t *testing.T, pub ed25519.PublicKey) string {
	t.Helper()

	der, err := x509.MarshalPKIXPublicKey(pub)
	require.NoError(t, err)

	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}

func privatePEM(t *testing.T, priv ed25519.PrivateKey) string {
	t.Helper()

	der, err := x509.MarshalPKCS8PrivateKey(priv)
	require.NoError(t, err)

	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

func escapeNewlines(s string) string {
	return strings.ReplaceAll(s, "\n", `\n`)
}

func TestParsePrivateKeyPEM(t *testing.T) {
	pub, priv := newKeyPair(t)
	privPEM := privatePEM(t, priv)

	for name, text := range map[string]string{"RealNewlines": privPEM, "EscapedNewlines": escapeNewlines(privPEM)} {
		t.Run(name, func(t *testing.T) {
			parsed, err := ParsePrivateKeyPEM(text)
			require.NoError(t, err)

			token, _, err := Sign(parsed, userID, time.Minute)
			require.NoError(t, err)
			_, err = Verify(NewKeySet(pub), token)
			assert.NoError(t, err)
		})
	}

	_, err := ParsePrivateKeyPEM("not a key")
	assert.Error(t, err)
}

func TestParsePublicKeysPEM(t *testing.T) {
	first, _ := newKeyPair(t)
	second, priv := newKeyPair(t)
	one, two := publicPEM(t, first), publicPEM(t, second)

	for name, tt := range map[string]struct {
		text string
		want KeySet
	}{
		"OneKey":          {one, NewKeySet(first)},
		"SeveralKeys":     {one + two, NewKeySet(first, second)},
		"EscapedNewlines": {escapeNewlines(one + two), NewKeySet(first, second)},
		"CRLF":            {strings.ReplaceAll(one+two, "\n", "\r\n"), NewKeySet(first, second)},
		"Duplicate":       {one + one, NewKeySet(first)},
	} {
		t.Run(name, func(t *testing.T) {
			keys, err := ParsePublicKeysPEM(tt.text)
			require.NoError(t, err)
			assert.Equal(t, tt.want, keys)
		})
	}

	for name, text := range map[string]string{
		"DamagedSecondBlock":   one + strings.Replace(two, "-----END", "-----EN", 1),
		"DamagedFirstBlock":    strings.Replace(one, "-----END", "-----EN", 1) + two,
		"DamagedFirstLine":     one[1:] + two,
		"DamagedSecondLine":    one + two[1:],
		"TextBetween":          one + "new key\n" + two,
		"DamagedSecondContent": one + "-----BEGIN PUBLIC KEY-----\nAAAA\n-----END PUBLIC KEY-----\n",
		"NoKeys":               "not a key",
		"Empty":                "",
		"Whitespace":           " \n\t\n",
		"PrivateKey":           privatePEM(t, priv),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParsePublicKeysPEM(text)
			assert.Error(t, err)
		})
	}
}

// The error reaches the startup panic, so it must not quote a private key
// pasted in by mistake.
func TestParsePublicKeysPEMKeepsAPrivateKeyOutOfTheError(t *testing.T) {
	pub, priv := newKeyPair(t)
	private := privatePEM(t, priv)
	body := strings.Split(private, "\n")[1]

	for _, text := range []string{private, publicPEM(t, pub) + private, escapeNewlines(private)} {
		_, err := ParsePublicKeysPEM(text)

		require.Error(t, err)
		assert.NotContains(t, err.Error(), body)
	}
}

func TestParsePublicKeysPEMRejectsAnRSAKey(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	require.NoError(t, err)

	_, err = ParsePublicKeysPEM(string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})))

	assert.ErrorContains(t, err, "not an Ed25519 key")
}
