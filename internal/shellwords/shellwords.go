// Package shellwords splits a line of command options that a user wrote.
package shellwords

import (
	"errors"
	"strings"
)

// Split splits a line into words the way a shell would: spaces separate
// words, and single or double quotes group them. Nothing else is special,
// since no shell ever reads the words.
func Split(s string) ([]string, error) {
	var (
		words []string
		cur   strings.Builder
		quote rune
		inArg bool
	)
	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote, inArg = r, true
		case r == ' ' || r == '\t' || r == '\n':
			if inArg {
				words = append(words, cur.String())
				cur.Reset()
				inArg = false
			}
		default:
			cur.WriteRune(r)
			inArg = true
		}
	}
	if quote != 0 {
		return nil, errors.New("unclosed quote in the extra arguments")
	}
	if inArg {
		words = append(words, cur.String())
	}
	return words, nil
}
