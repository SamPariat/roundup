// Package profile checks the name and username a user picks. Shared so
// auth-service at signup and user-service, which stores them, agree on what is
// valid.
package profile

import (
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxNameLength is the longest name, in characters.
const maxNameLength = 50

var (
	// ErrInvalidName is returned by Name for a name it rejects.
	ErrInvalidName = errors.New("name must be 1 to 50 characters")

	// ErrInvalidUsername is returned by Username for a username it rejects.
	ErrInvalidUsername = errors.New("username must be 3 to 20 characters: letters, digits or underscores")
)

// username matches a username in its stored form.
var username = regexp.MustCompile(`^[a-z0-9_]{3,20}$`)

// unprintable reports whether r is a control character or one that changes the
// text direction, which could make a name read as someone else's.
func unprintable(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)
}

// Name returns name without surrounding spaces, or ErrInvalidName if it is
// blank, too long or holds unprintable characters.
func Name(name string) (string, error) {
	name = strings.TrimSpace(name)

	if name == "" || utf8.RuneCountInString(name) > maxNameLength || strings.ContainsFunc(name, unprintable) {
		return "", ErrInvalidName
	}

	return name, nil
}

// Username returns the form a username is stored and looked up in: lowercase,
// without surrounding spaces. Returns ErrInvalidUsername if it is not valid.
func Username(name string) (string, error) {
	name = strings.ToLower(strings.TrimSpace(name))

	if !username.MatchString(name) {
		return "", ErrInvalidUsername
	}

	return name, nil
}
