// Package cssmin removes comments and spare whitespace from a stylesheet.
// It never touches the space before a colon or inside a string, because a
// space there can be a descendant combinator (".a :is(b)") or part of a
// value; it only trims around braces, semicolons and commas.
package cssmin

import "strings"

// Minify returns css without comments and with whitespace collapsed.
func Minify(css []byte) []byte {
	var b strings.Builder
	s := string(css)
	var quote byte
	space := false
	last := byte(0)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			b.WriteByte(c)
			if c == '\\' && i+1 < len(s) {
				i++
				b.WriteByte(s[i])
			} else if c == quote {
				quote = 0
			}
			last = c
			continue
		}
		if c == '/' && i+1 < len(s) && s[i+1] == '*' {
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				break
			}
			i += end + 3
			space = true
			continue
		}
		if c == ' ' || c == '\n' || c == '\t' || c == '\r' {
			space = true
			continue
		}
		if space {
			if !trims(last) && !trims(c) && b.Len() > 0 {
				b.WriteByte(' ')
			}
			space = false
		}
		if c == '"' || c == '\'' {
			quote = c
		}
		b.WriteByte(c)
		last = c
	}
	return []byte(b.String())
}

func trims(c byte) bool { return c == '{' || c == '}' || c == ';' || c == ',' }
