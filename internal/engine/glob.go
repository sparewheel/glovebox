package engine

import (
	"errors"
	"fmt"
)

var ErrBadPattern = errors.New("bad pattern")

/*
@matchGlob reports whether s matches pattern, which must pass checkGlob.
* matches any run of bytes and ? any one byte; [abc] and [a-z] match one byte
of the class, [^abc] or [!abc] one byte outside it; \ takes the next byte
as it is. Unlike path.Match, * also matches '/'. It works on bytes, not runes.
*/
func matchGlob(pattern, s string) bool {
	p, i := 0, 0
	star, from := -1, 0 // the last * seen, and where in s its match ends

	for i < len(s) {
		if p < len(pattern) {
			switch c := pattern[p]; c {
			case '*':
				star, from = p, i
				p++

				continue
			case '?':
				p++
				i++

				continue
			case '[':
				if matched, end, _ := parseClass(pattern, p, s[i]); matched {
					p = end
					i++

					continue
				}
			case '\\':
				if p+1 < len(pattern) && pattern[p+1] == s[i] {
					p += 2
					i++

					continue
				}
			default:
				if c == s[i] {
					p++
					i++

					continue
				}
			}
		}

		// No match here: let the last * take one more byte and try again.
		// Each other token matches exactly one byte, so going back further
		// cannot help.
		if star < 0 {
			return false
		}

		from++
		p, i = star+1, from
	}

	for p < len(pattern) && pattern[p] == '*' {
		p++
	}

	return p == len(pattern)
}

/*
@checkGlob reports an unclosed class or a trailing backslash in pattern.
*/
func checkGlob(pattern string) error {
	for p := 0; p < len(pattern); p++ {
		switch pattern[p] {
		case '\\':
			if p+1 == len(pattern) {
				return fmt.Errorf("%w: %q ends with a backslash", ErrBadPattern, pattern)
			}

			p++
		case '[':
			_, end, ok := parseClass(pattern, p, 0)

			if !ok {
				return fmt.Errorf("%w: %q has a [ that is not closed", ErrBadPattern, pattern)
			}

			p = end - 1
		}
	}

	return nil
}

/*
@parseClass reads the class that starts with the [ at pattern[p] and reports
whether c is in it and where the class ends. ok is false if it is not closed.
A ] right after [ or [^ is part of the class, and a-z is a range of bytes.
*/
func parseClass(pattern string, p int, c byte) (matched bool, end int, ok bool) {
	p++
	negate := p < len(pattern) && (pattern[p] == '^' || pattern[p] == '!')

	if negate {
		p++
	}

	in := false

	for first := true; p < len(pattern); first = false {
		lo := pattern[p]

		if lo == ']' && !first {
			return in != negate, p + 1, true
		}

		if lo == '\\' {
			if p++; p == len(pattern) {
				break
			}

			lo = pattern[p]
		}

		hi := lo

		if p+2 < len(pattern) && pattern[p+1] == '-' && pattern[p+2] != ']' {
			p += 2
			hi = pattern[p]

			if hi == '\\' {
				if p++; p == len(pattern) {
					break
				}

				hi = pattern[p]
			}
		}

		if lo <= c && c <= hi {
			in = true
		}

		p++
	}

	return false, 0, false
}
