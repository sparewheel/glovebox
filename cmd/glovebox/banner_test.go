package main

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestRenderBanner(t *testing.T) {
	rows := []bannerRow{
		{"Address", "127.0.0.1:7461"},
		{"Data", "/данные/очень/длинный/путь/до/каталога/с/журналом/glovebox"},
	}

	plain := renderBanner(false, rows...)

	if strings.Contains(plain, "\x1b") {
		t.Error("color codes in a banner without color")
	}

	width := 0

	for line := range strings.Lines(plain) {
		line = strings.TrimSpace(line)

		if !strings.ContainsAny(line, "╭│╰") {
			continue
		}

		n := utf8.RuneCountInString(line)

		if width == 0 {
			width = n
		}

		if n != width {
			t.Errorf("box line is %d wide, want %d: %s", n, width, line)
		}
	}

	if width == 0 {
		t.Error("no box in the banner")
	}

	for _, r := range rows {
		if !strings.Contains(plain, r.value) {
			t.Errorf("no %q in the banner", r.value)
		}
	}

	if !strings.Contains(renderBanner(true, rows...), "\x1b[1mglovebox "+version+"\x1b[0m") {
		t.Error("the title is not bold in a banner with color")
	}
}
