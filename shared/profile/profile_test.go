package profile

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNameAccepts(t *testing.T) {
	for in, want := range map[string]string{
		"Asha":                  "Asha",
		"  Asha Rao ":           "Asha Rao",
		"田中倫":                   "田中倫",
		strings.Repeat("é", 50): strings.Repeat("é", 50),
	} {
		got, err := Name(in)

		require.NoError(t, err, in)
		assert.Equal(t, want, got)
	}
}

func TestNameRejects(t *testing.T) {
	for _, in := range []string{"", "   ", strings.Repeat("a", 51), "a\x00b", "a\nb", "a\u202Eb"} {
		_, err := Name(in)

		assert.ErrorIs(t, err, ErrInvalidName, "%q", in)
	}
}

func TestUsernameAccepts(t *testing.T) {
	for in, want := range map[string]string{
		"asha":                  "asha",
		" Asha_99 ":             "asha_99",
		"abc":                   "abc",
		strings.Repeat("a", 20): strings.Repeat("a", 20),
		// The Kelvin sign lowercases to a plain k, so it is stored as one.
		"\u212Aelvin": "kelvin",
	} {
		got, err := Username(in)

		require.NoError(t, err, in)
		assert.Equal(t, want, got)
	}
}

func TestUsernameRejects(t *testing.T) {
	for _, in := range []string{"", "ab", strings.Repeat("a", 21), "a b c", "asha-rao", "@asha", "ashä", "asha\n1"} {
		_, err := Username(in)

		assert.ErrorIs(t, err, ErrInvalidUsername, "%q", in)
	}
}
