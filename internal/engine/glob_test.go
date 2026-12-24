package engine

import (
	"errors"
	"strings"
	"testing"
)

func TestMatchGlob(t *testing.T) {
	tests := []struct {
		pattern, s string
		want       bool
	}{
		{"*", "", true},
		{"*", "a/b:c", true},
		{"user:*", "user:1", true},
		{"user:*", "users", false},
		{"a?c", "abc", true},
		{"a?c", "ac", false},
		{"*a*b", "xaxb", true},
		{"*a*b", "xbxa", false},
		{"*a*a*b", "aaaaaaaab", true},
		{"a*", "", false},
		{"*?", "", false},
		{"*?", "x", true},
		{"[abc]x", "bx", true},
		{"[abc]x", "dx", false},
		{"[a-c]", "b", true},
		{"[a-c]", "d", false},
		{"[^a-c]", "d", true},
		{"[^a-c]", "b", false},
		{"[!a]", "b", true},
		{"[]a]", "]", true},
		{"[a-]", "-", true},
		{"[\\]]", "]", true},
		{"\\*", "*", true},
		{"\\*", "a", false},
		{"h\\?llo", "h?llo", true},
		{"h\\?llo", "hello", false},
		{"", "", true},
		{"", "a", false},
	}

	for _, tt := range tests {
		if err := checkGlob(tt.pattern); err != nil {
			t.Fatalf("%q: %v", tt.pattern, err)
		}

		if got := matchGlob(tt.pattern, tt.s); got != tt.want {
			t.Errorf("matchGlob(%q, %q) = %v, want %v", tt.pattern, tt.s, got, tt.want)
		}
	}
}

func TestCheckGlob(t *testing.T) {
	for _, pattern := range []string{"[abc", "abc\\", "[\\", "[^", "[]", "x[a-"} {
		if err := checkGlob(pattern); !errors.Is(err, ErrBadPattern) {
			t.Errorf("%q: got %v, want ErrBadPattern", pattern, err)
		}
	}
}

/*
@TestMatchGlobLong makes sure a pattern with many stars stays fast on a long key.
*/
func TestMatchGlobLong(t *testing.T) {
	key := strings.Repeat("a", 64<<10)

	if matchGlob("*a*a*a*a*a*b", key) {
		t.Fatal("matched a key without b")
	}
}

/*
@FuzzMatchGlob checks that a valid pattern matches itself once its special
bytes are escaped, and that nothing panics.
*/
func FuzzMatchGlob(f *testing.F) {
	f.Add("user:*", "user:1")
	f.Add("[a-c]?\\*", "b1*")

	f.Fuzz(func(t *testing.T, pattern, s string) {
		if checkGlob(pattern) == nil {
			matchGlob(pattern, s)
		}

		var b strings.Builder

		for i := range len(s) {
			if strings.IndexByte(`*?[\`, s[i]) >= 0 {
				b.WriteByte('\\')
			}

			b.WriteByte(s[i])
		}

		if !matchGlob(b.String(), s) {
			t.Fatalf("%q does not match itself as %q", s, b.String())
		}
	})
}
