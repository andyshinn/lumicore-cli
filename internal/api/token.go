package api

import "errors"

// Token is the secret of a device. It prints as "[hidden]", so that it cannot get into a message by
// accident. Convert it with string(t) where the real value is needed.
type Token string

const hidden = "[hidden]"

// The firmware's tokens have 32 characters, and it reads at most 95 of the whole header.
const maxTokenLength = 80

// String hides the token, for %v, %s and %q.
func (Token) String() string { return hidden }

// GoString hides it for %#v.
func (Token) GoString() string { return hidden }

// MarshalText hides it in JSON.
func (Token) MarshalText() ([]byte, error) { return []byte(hidden), nil }

// ParseToken checks a token from outside. Its errors never contain the text.
func ParseToken(text string) (Token, error) {
	if text == "" {
		return "", errors.New("the token is empty")
	}
	if len(text) > maxTokenLength {
		return "", errors.New("the token is too long")
	}
	for i := range len(text) {
		if text[i] <= ' ' || text[i] > '~' {
			return "", errors.New("the token contains a space or a character that no token has")
		}
	}
	return Token(text), nil
}
