package app

import (
	"strings"
	"testing"
)

func TestValidateName(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		input string
		valid bool
	}{
		{"simple", "blog", true},
		{"digits and hyphens", "my-app-2", true},
		{"shortest", "abc", true},
		{"longest", strings.Repeat("a", 40), true},

		{"empty", "", false},
		{"too short", "ab", false},
		{"too long", strings.Repeat("a", 41), false},
		{"upper case", "Blog", false},
		{"starts with digit", "1app", false},
		{"looks like a flag", "-rf", false},
		{"ends with hyphen", "app-", false},
		{"punycode lookalike", "xn--pple-43d", false},
		{"dot adds a subdomain", "a.b.c", false},
		{"path", "../etc", false},
		{"shell characters", "app;id", false},
		{"trailing newline", "blog\n", false},
		{"non-ASCII", "blög", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if err := ValidateName(tt.input); (err == nil) != tt.valid {
				t.Errorf("ValidateName(%q) error = %v, want valid = %v", tt.input, err, tt.valid)
			}
		})
	}
}

func TestParseRepoURL(t *testing.T) {
	t.Parallel()
	const want = "https://github.com/octocat/Hello-World.git"
	for _, in := range []string{
		"https://github.com/octocat/Hello-World",
		"https://github.com/octocat/Hello-World.git",
		"https://github.com/octocat/Hello-World/",
	} {
		t.Run("accepts "+in, func(t *testing.T) {
			t.Parallel()
			got, err := ParseRepoURL(in)
			if err != nil || got != want {
				t.Errorf("ParseRepoURL(%q) = %q, %v; want %q", in, got, err, want)
			}
		})
	}

	rejected := map[string]string{
		"empty":                   "",
		"plain http":              "http://github.com/o/r",
		"ssh":                     "git@github.com:o/r.git",
		"local file":              "file:///etc",
		"local path":              "/etc/passwd",
		"git helper program":      "ext::sh -c id",
		"flag":                    "--upload-pack=id",
		"other host":              "https://example.com/o/r",
		"lookalike host":          "https://github.com.evil.test/o/r",
		"host after a fake login": "https://github.com@evil.test/o/r",
		"port":                    "https://github.com:8443/o/r",
		"query":                   "https://github.com/o/r?x=1",
		"fragment":                "https://github.com/o/r#x",
		"missing repo":            "https://github.com/o",
		"extra path":              "https://github.com/o/r/tree/main",
		"parent folder":           "https://github.com/o/..",
		"only .git":               "https://github.com/o/.git",
		"encoded slash":           "https://github.com/o/a%2Fb",
		"space":                   "https://github.com/o/a b",
	}
	for name, in := range rejected {
		t.Run("rejects "+name, func(t *testing.T) {
			t.Parallel()
			if got, err := ParseRepoURL(in); err == nil {
				t.Errorf("ParseRepoURL(%q) = %q, want an error", in, got)
			}
		})
	}
}

func TestParseRepoURLDoesNotRepeatSecrets(t *testing.T) {
	t.Parallel()
	for _, in := range []string{
		"https://user:s3cret@github.com/o/r",
		"https://user:s3cret@github.com:bad/o/r",
	} {
		_, err := ParseRepoURL(in)
		if err == nil {
			t.Fatalf("ParseRepoURL(%q) succeeded, want an error", in)
		}
		if strings.Contains(err.Error(), "s3cret") {
			t.Errorf("error repeats the password: %v", err)
		}
	}
}
