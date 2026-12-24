package main

import (
	"errors"
	"strings"
	"testing"
)

func TestParseArgs(t *testing.T) {
	t.Parallel()
	for args, valid := range map[string]bool{
		"deploy URL --name blog":       true,
		"deploy --name blog URL":       true,
		"deploy URL --name=blog":       true,
		"":                             false,
		"help":                         false,
		"deploy":                       false,
		"deploy URL":                   false,
		"deploy --name blog":           false,
		"deploy URL --name":            false,
		"deploy URL extra --name blog": false,
		"deploy URL --title blog":      false,
	} {
		repo, name, err := parseArgs(strings.Fields(args))
		switch {
		case valid && (err != nil || repo != "URL" || name != "blog"):
			t.Errorf("parseArgs(%q) = %q, %q, %v", args, repo, name, err)
		case !valid && !errors.Is(err, errUsage):
			t.Errorf("parseArgs(%q) error = %v, want errUsage", args, err)
		}
	}
}
