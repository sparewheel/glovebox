package main

import (
	"errors"
	"slices"
	"testing"
)

func TestSplitLine(t *testing.T) {
	tests := []struct {
		line string
		want []string
	}{
		{``, nil},
		{`   `, nil},
		{`  get   a `, []string{"get", "a"}},
		{"get\ta", []string{"get", "a"}},
		{`set k "hello world"`, []string{"set", "k", "hello world"}},
		{`set "" x`, []string{"set", "", "x"}},
		{`set k ''`, []string{"set", "k", ""}},
		{`set k 'it''s'`, []string{"set", "k", "its"}},
		{`a"b c"d`, []string{"ab cd"}},
		{`set k "a\"b"`, []string{"set", "k", `a"b`}},
		{`set k "a\\b"`, []string{"set", "k", `a\b`}},
		{`set k "1\n2\t3\r"`, []string{"set", "k", "1\n2\t3\r"}},
		{`set k '$HOME \n'`, []string{"set", "k", `$HOME \n`}},
		{`set ключ "значение с пробелом"`, []string{"set", "ключ", "значение с пробелом"}},
	}

	for _, tt := range tests {
		got, err := splitLine(tt.line)

		if err != nil || !slices.Equal(got, tt.want) {
			t.Errorf("splitLine(%q) = %q, %v; want %q", tt.line, got, err, tt.want)
		}
	}
}

func TestSplitLineErrors(t *testing.T) {
	tests := []struct {
		line string
		want error // nil: any error
	}{
		{`set k "oops`, errUnclosedQuote},
		{`set k 'oops`, errUnclosedQuote},
		{`set k "ends with \`, errUnclosedQuote},
		{`set k "\q"`, nil},
	}

	for _, tt := range tests {
		got, err := splitLine(tt.line)

		if err == nil || (tt.want != nil && !errors.Is(err, tt.want)) {
			t.Errorf("splitLine(%q) = %q, %v; want error %v", tt.line, got, err, tt.want)
		}
	}
}
