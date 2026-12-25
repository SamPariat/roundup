package application

import (
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"time"

	"github.com/SamPariat/roundup/services/auth-service/internal/domain"
	"github.com/SamPariat/roundup/shared/authtoken"
)

// tokenBytes is the length of an opaque token before encoding: 256 bits, far
// beyond guessing range.
const tokenBytes = 32

// TokenIssuer mints access tokens (Ed25519 JWTs via shared/authtoken) and
// opaque refresh tokens. Shared by the login and refresh use cases.
type TokenIssuer struct {
	privateKey    ed25519.PrivateKey
	accessTTL     time.Duration
	refreshTTL    time.Duration
	sessionMaxAge time.Duration
	now           func() time.Time
}

// NewTokenIssuer constructs a TokenIssuer that signs with privateKey.
func NewTokenIssuer(privateKey ed25519.PrivateKey, accessTTL, refreshTTL, sessionMaxAge time.Duration) *TokenIssuer {
	return &TokenIssuer{privateKey: privateKey, accessTTL: accessTTL, refreshTTL: refreshTTL, sessionMaxAge: sessionMaxAge, now: time.Now}
}

// refreshExpiresAt is when a refresh token issued now stops working: after
// refreshTTL, but never later than sessionMaxAge after the session began, so
// refreshing cannot keep a session alive forever. A result that is not in the
// future means the session itself is over.
func (i *TokenIssuer) refreshExpiresAt(sessionCreatedAt time.Time) time.Time {
	expiresAt := i.now().Add(i.refreshTTL)

	if end := sessionCreatedAt.Add(i.sessionMaxAge); end.Before(expiresAt) {
		return end
	}

	return expiresAt
}

// newSession prepares a session's first refresh token. The repository stores
// the returned session together with whatever proved who the user is, and only
// then is the token handed out, with pair.
func (i *TokenIssuer) newSession() (string, domain.NewSession, error) {
	refresh, hash, err := newToken()
	if err != nil {
		return "", domain.NewSession{}, err
	}

	return refresh, domain.NewSession{TokenHash: hash, ExpiresAt: i.refreshExpiresAt(i.now())}, nil
}

// pair signs an access token for userID and bundles it with refresh.
func (i *TokenIssuer) pair(userID, refresh string, refreshExpiresAt time.Time) (*domain.TokenPair, error) {
	access, accessExpiresAt, err := authtoken.Sign(i.privateKey, userID, i.accessTTL)
	if err != nil {
		return nil, err
	}

	return &domain.TokenPair{
		AccessToken:           access,
		AccessTokenExpiresAt:  accessExpiresAt,
		RefreshToken:          refresh,
		RefreshTokenExpiresAt: refreshExpiresAt,
	}, nil
}

// newToken returns an opaque token (a refresh token, challenge or add-passkey
// token), 32 random bytes base64url-encoded, and the hash to store. It has full
// entropy, so a fast SHA-256 is enough; slow hashes like bcrypt only matter for
// guessable secrets such as passwords.
func newToken() (token string, hash []byte, err error) {
	raw := make([]byte, tokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, fmt.Errorf("generate token: %w", err)
	}

	token = base64.RawURLEncoding.EncodeToString(raw)

	return token, hashToken(token), nil
}

// nextRefreshToken derives the token that replaces old. A repeated refresh gets
// the same one again, although only hashes are stored. The signing key keeps
// anyone who holds an old token from computing the ones after it.
func (i *TokenIssuer) nextRefreshToken(old string) string {
	mac := hmac.New(sha256.New, i.privateKey.Seed())
	mac.Write([]byte("refresh-token:" + old))

	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// hashToken is the lookup key an opaque token is stored under.
func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))

	return sum[:]
}
