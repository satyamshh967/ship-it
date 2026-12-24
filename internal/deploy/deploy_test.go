package deploy

import (
	"bytes"
	"io"
	"strings"
	"testing"
)

func TestNewRejectsBadDomains(t *testing.T) {
	t.Parallel()
	for domain, valid := range map[string]bool{
		"localhost":               true,
		"shipit-apps.com":         true,
		"apps.example.co.uk":      true,
		"":                        false,
		"Example.com":             false,
		"example.com.":            false,
		"-example.com":            false,
		"example..com":            false,
		"example.com {\n}":        false, // would become part of Caddy's configuration
		"https://example.com":     false,
		strings.Repeat("a.", 101): false,
	} {
		if _, err := New(domain, io.Discard); (err == nil) != valid {
			t.Errorf("New(%q) error = %v, want valid = %v", domain, err, valid)
		}
	}
}

func TestPlainTextDropsEscapeCodes(t *testing.T) {
	t.Parallel()
	var got bytes.Buffer
	in := "ok\tdone\n\x1b[2J\x1b]0;title\x07\r\x7fend é"
	n, err := plainText{&got}.Write([]byte(in))
	if err != nil || n != len(in) {
		t.Fatalf("Write = %d, %v; want %d, nil", n, err, len(in))
	}
	if want := "ok\tdone\n[2J]0;titleend é"; got.String() != want {
		t.Errorf("got %q, want %q", got.String(), want)
	}
}
