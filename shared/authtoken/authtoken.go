// Package authtoken signs and verifies Roundup access tokens: short-lived JWTs
// signed with Ed25519. auth-service holds the private key and signs; the
// gateway holds only public keys and verifies, so it can check tokens
// locally without being able to mint them. Each token names the key that signed
// it, so the gateway can trust an old and a new key while one replaces the other.
//
// This is the only place that knows the token format. Keep issuer, audience
// and algorithm checks here so signer and verifier can never drift apart.
package authtoken

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

const (
	// Issuer is the iss claim: tokens are only ever minted by auth-service.
	Issuer = "roundup-auth"

	// Audience is the aud claim: tokens are only valid for the Roundup API.
	Audience = "roundup"

	// keyIDHeader is the JWT header that names the signing key.
	keyIDHeader = "kid"
)

// pemBegin starts every PEM block.
var pemBegin = []byte("-----BEGIN ")

// ErrInvalidToken is returned by Verify for any token that must be rejected:
// bad signature, unknown key, wrong algorithm, wrong issuer or audience,
// expired, or a subject that is not a user ID.
var ErrInvalidToken = errors.New("invalid access token")

// KeySet holds the public keys tokens may be signed with, by key ID.
type KeySet map[string]ed25519.PublicKey

// NewKeySet returns the KeySet that accepts tokens signed by any of keys.
func NewKeySet(keys ...ed25519.PublicKey) KeySet {
	set := make(KeySet, len(keys))
	for _, key := range keys {
		set[keyID(key)] = key
	}

	return set
}

// keyID derives a key's ID from the key itself, so signer and verifier agree
// on it without configuring one.
func keyID(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)

	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// Claims is what a verified access token says about the caller.
type Claims struct {
	// UserID is the authenticated user's UUID (the sub claim).
	UserID string

	// ExpiresAt is when the token stops being accepted.
	ExpiresAt time.Time
}

// Sign returns an access token for userID that expires after ttl, along with
// its expiry time (truncated to whole seconds, as stored in the token). The
// token's kid header names priv's public key.
func Sign(priv ed25519.PrivateKey, userID string, ttl time.Duration) (string, time.Time, error) {
	now := time.Now()
	claims := jwt.RegisteredClaims{
		Issuer:    Issuer,
		Subject:   userID,
		Audience:  jwt.ClaimStrings{Audience},
		IssuedAt:  jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(now.Add(ttl)),
	}

	pub, ok := priv.Public().(ed25519.PublicKey)
	if !ok {
		return "", time.Time{}, errors.New("sign access token: not an Ed25519 key")
	}

	unsigned := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims)
	unsigned.Header[keyIDHeader] = keyID(pub)

	token, err := unsigned.SignedString(priv)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("sign access token: %w", err)
	}

	return token, claims.ExpiresAt.Time, nil
}

// Verify checks token against the key in keys that its kid header names and
// returns its claims. The header only selects among trusted keys; a missing or
// unknown kid is rejected. Only EdDSA is accepted, which rules out "alg: none"
// and HMAC algorithm-confusion attacks. Every failure wraps ErrInvalidToken.
func Verify(keys KeySet, token string) (Claims, error) {
	var claims jwt.RegisteredClaims

	_, err := jwt.ParseWithClaims(token, &claims,
		func(t *jwt.Token) (any, error) {
			id, _ := t.Header[keyIDHeader].(string)

			pub, ok := keys[id]
			if !ok {
				return nil, errors.New("unknown signing key")
			}

			return pub, nil
		},
		jwt.WithValidMethods([]string{jwt.SigningMethodEdDSA.Alg()}),
		jwt.WithIssuer(Issuer),
		jwt.WithAudience(Audience),
		jwt.WithExpirationRequired(),
	)
	if err != nil {
		return Claims{}, fmt.Errorf("%w: %w", ErrInvalidToken, err)
	}

	if _, err := uuid.Parse(claims.Subject); err != nil {
		return Claims{}, fmt.Errorf("%w: subject is not a user ID", ErrInvalidToken)
	}

	return Claims{UserID: claims.Subject, ExpiresAt: claims.ExpiresAt.Time}, nil
}

// ParsePrivateKeyPEM parses a PKCS #8 Ed25519 private key, as written by
// `openssl genpkey -algorithm ed25519`. Literal "\n" sequences are accepted
// in place of newlines, for platforms that store env vars on one line.
func ParsePrivateKeyPEM(pemText string) (ed25519.PrivateKey, error) {
	key, err := jwt.ParseEdPrivateKeyFromPEM([]byte(unescapeNewlines(pemText)))
	if err != nil {
		return nil, fmt.Errorf("parse Ed25519 private key: %w", err)
	}

	priv, ok := key.(ed25519.PrivateKey)
	if !ok {
		return nil, errors.New("parse Ed25519 private key: not an Ed25519 key")
	}

	return priv, nil
}

// ParsePublicKeysPEM parses one or more PKIX Ed25519 public keys, one PEM block
// after another, each as written by `openssl pkey -pubout`. Literal "\n"
// sequences are accepted in place of newlines. It fails on anything it cannot
// read, so a damaged key is noticed at startup and not when its tokens fail.
func ParsePublicKeysPEM(pemText string) (KeySet, error) {
	var keys []ed25519.PublicKey

	text := bytes.TrimSpace([]byte(unescapeNewlines(pemText)))
	for len(text) > 0 {
		block, rest := pem.Decode(text)

		// pem.Decode silently skips whatever it cannot read before the block.
		if block == nil || !bytes.HasPrefix(text, pemBegin) || bytes.Count(text[:len(text)-len(rest)], pemBegin) != 1 {
			return nil, fmt.Errorf("parse Ed25519 public key %d: malformed PEM", len(keys)+1)
		}

		key, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("parse Ed25519 public key %d: %w", len(keys)+1, err)
		}

		pub, ok := key.(ed25519.PublicKey)
		if !ok {
			return nil, fmt.Errorf("parse Ed25519 public key %d: not an Ed25519 key", len(keys)+1)
		}

		keys = append(keys, pub)
		text = bytes.TrimSpace(rest)
	}

	if len(keys) == 0 {
		return nil, errors.New("parse Ed25519 public keys: none given")
	}

	return NewKeySet(keys...), nil
}

func unescapeNewlines(s string) string {
	return strings.ReplaceAll(s, `\n`, "\n")
}
