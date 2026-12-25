package application

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"fmt"
	"strings"

	"github.com/SamPariat/roundup/services/auth-service/internal/domain"
)

const (
	// recoveryCodeBytes is the entropy of a recovery code: 128 bits.
	recoveryCodeBytes = 16

	// recoveryCodeGroup is how many characters are shown between dashes.
	recoveryCodeGroup = 4
)

// recoveryEncoding is Crockford's base32, which leaves out I, L, O and U so a
// code copied by hand is not misread.
var recoveryEncoding = base32.NewEncoding("0123456789ABCDEFGHJKMNPQRSTVWXYZ").WithPadding(base32.NoPadding)

// recoveryTypos drops separators and reads the letters Crockford leaves out as
// the digits they look like.
var recoveryTypos = strings.NewReplacer(" ", "", "-", "", "O", "0", "I", "1", "L", "1")

// BeginRecovery starts replacing a lost passkey. The code is not used up here,
// so giving up halfway does not lock the user out; FinishRegistration replaces
// it. The challenge remembers which code started it.
func (u *PasskeyUseCase) BeginRecovery(ctx context.Context, code string) (*domain.IssuedChallenge, error) {
	codeHash, err := hashRecoveryCode(code)
	if err != nil {
		return nil, err
	}

	userID, err := u.accounts.UserByRecoveryCode(ctx, codeHash)
	if err != nil {
		return nil, err
	}

	user, err := u.users.User(ctx, userID)
	if err != nil {
		return nil, err
	}

	// No exclusions: the old passkeys are about to be removed, and the new one
	// may well live where an old one does.
	return u.beginRegistration(ctx, *user, nil, domain.Challenge{
		Kind:   domain.ChallengeRecovery,
		UserID: userID,
		Data:   domain.ChallengeData{CodeHash: codeHash},
	})
}

// newRecoveryCode returns a code as the user sees it, and the hash to store.
func newRecoveryCode() (string, []byte, error) {
	raw := make([]byte, recoveryCodeBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, fmt.Errorf("generate recovery code: %w", err)
	}

	encoded := recoveryEncoding.EncodeToString(raw)

	var code strings.Builder

	for i, r := range encoded {
		if i > 0 && i%recoveryCodeGroup == 0 {
			code.WriteByte('-')
		}

		code.WriteRune(r)
	}

	sum := sha256.Sum256(raw)

	return code.String(), sum[:], nil
}

// hashRecoveryCode reads a typed code, ignoring case and separators, and
// returns the hash it is stored under. A fast hash is enough for 128 random bits.
func hashRecoveryCode(code string) ([]byte, error) {
	raw, err := recoveryEncoding.DecodeString(recoveryTypos.Replace(strings.ToUpper(code)))
	if err != nil || len(raw) != recoveryCodeBytes {
		return nil, domain.ErrInvalidRecoveryCode
	}

	sum := sha256.Sum256(raw)

	return sum[:], nil
}
