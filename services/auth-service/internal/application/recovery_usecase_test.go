package application

import (
	"strings"
	"testing"

	"github.com/SamPariat/roundup/services/auth-service/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func lowerWithoutDashes(code string) string {
	return strings.ToLower(strings.ReplaceAll(code, "-", ""))
}

func TestRecoveryCodeRoundTrip(t *testing.T) {
	code, hash, err := newRecoveryCode()
	require.NoError(t, err)
	assert.Len(t, strings.ReplaceAll(code, "-", ""), 26)

	for _, typed := range []string{code, lowerWithoutDashes(code), strings.ReplaceAll(code, "-", " ")} {
		got, err := hashRecoveryCode(typed)
		require.NoError(t, err, typed)
		assert.Equal(t, hash, got, typed)
	}

	other, _, err := newRecoveryCode()
	require.NoError(t, err)
	assert.NotEqual(t, code, other)
}

// Letters that look like digits are read as them.
func TestRecoveryCodeReadsLookalikes(t *testing.T) {
	want, err := hashRecoveryCode("0111" + strings.Repeat("0", 22))
	require.NoError(t, err)

	got, err := hashRecoveryCode("oIiL" + strings.Repeat("O", 22))
	require.NoError(t, err)

	assert.Equal(t, want, got)
}

func TestRecoveryCodeRejects(t *testing.T) {
	for _, code := range []string{"", "0000", strings.Repeat("0", 25), strings.Repeat("0", 27), strings.Repeat("U", 26), strings.Repeat("é", 26)} {
		_, err := hashRecoveryCode(code)

		assert.ErrorIs(t, err, domain.ErrInvalidRecoveryCode, "%q", code)
	}
}

// A pasted code often carries a line break, which is read past. Other
// separators an editor might substitute are not.
func TestRecoveryCodeSeparators(t *testing.T) {
	code, hash, err := newRecoveryCode()
	require.NoError(t, err)

	got, err := hashRecoveryCode(code + "\r\n")
	require.NoError(t, err)
	assert.Equal(t, hash, got)

	for _, separator := range []string{"\t", "_", "\u00a0", "\u2013", "."} {
		_, err := hashRecoveryCode(strings.ReplaceAll(code, "-", separator))

		require.ErrorIs(t, err, domain.ErrInvalidRecoveryCode, "%q", separator)
	}

	for _, bad := range []string{code + "0", code[:len(code)-1], strings.Repeat("0", 1<<16)} {
		_, err := hashRecoveryCode(bad)

		assert.ErrorIs(t, err, domain.ErrInvalidRecoveryCode, "%d characters", len(bad))
	}
}
