package rules

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

const (
	maxSQL   = 8 << 10
	maxDepth = 64
)

type token struct {
	kind byte // i identifier, n number, s string, q double quoted, p punctuation, 0 end
	text string
}

func lex(src string) ([]token, error) {
	var out []token
	for i := 0; i < len(src); {
		c := src[i]
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
			i++
		case c == '\'' || c == '"':
			var s strings.Builder
			j := i + 1
			for ; ; j++ {
				if j >= len(src) {
					return nil, errors.New("unterminated string")
				}
				if src[j] == c {
					// A doubled quote stands for itself.
					if j+1 < len(src) && src[j+1] == c {
						j++
					} else {
						break
					}
				}
				s.WriteByte(src[j])
			}
			kind := byte('s')
			if c == '"' {
				kind = 'q'
			}
			out = append(out, token{kind, s.String()})
			i = j + 1
		case c >= '0' && c <= '9':
			j := i
			for j < len(src) && (src[j] >= '0' && src[j] <= '9' || src[j] == '.' || src[j] == 'e' || src[j] == 'E' ||
				(src[j] == '-' || src[j] == '+') && (src[j-1] == 'e' || src[j-1] == 'E')) {
				j++
			}
			out = append(out, token{'n', src[i:j]})
			i = j
		case isIdent(c):
			j := i
			for j < len(src) && (isIdent(src[j]) || src[j] >= '0' && src[j] <= '9') {
				j++
			}
			out = append(out, token{'i', src[i:j]})
			i = j
		default:
			if i+1 < len(src) && slices.Contains([]string{"!=", "<>", "<=", ">=", "=~", "!~"}, src[i:i+2]) {
				out = append(out, token{'p', src[i : i+2]})
				i += 2
			} else if strings.IndexByte("=<>+-*/%(),.[]", c) >= 0 {
				out = append(out, token{'p', string(c)})
				i++
			} else {
				return nil, fmt.Errorf("unexpected character %q", c)
			}
		}
	}
	return append(out, token{}), nil
}

func isIdent(c byte) bool {
	return c == '_' || c == '$' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}
