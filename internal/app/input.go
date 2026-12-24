// Package app holds the rules for what a user may ask ShipIt to deploy.
package app

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

const (
	minNameLen = 3
	maxNameLen = 40
)

var (
	namePattern  = regexp.MustCompile(`^[a-z][a-z0-9-]*[a-z0-9]$`)
	ownerPattern = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$`)
	repoPattern  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
)

// ValidateName checks an app name. The name becomes a hostname label, a container name and an
// image name, so it is limited to what is safe in all three.
func ValidateName(name string) error {
	if len(name) < minNameLen || len(name) > maxNameLen {
		return fmt.Errorf("app name must be %d to %d characters long", minNameLen, maxNameLen)
	}
	if !namePattern.MatchString(name) {
		return errors.New("app name may use only a-z, 0-9 and hyphens, must start with a letter and must not end with a hyphen")
	}
	// "xn--" labels display as other alphabets, which allows lookalike addresses.
	if strings.Contains(name, "--") {
		return errors.New("app name must not contain two hyphens in a row")
	}
	return nil
}

// ParseRepoURL accepts https://github.com/OWNER/REPO, with or without ".git", and returns the
// clone URL rebuilt from its checked parts. Everything else is refused, because git also
// understands local paths, ssh and helper programs.
func ParseRepoURL(raw string) (string, error) {
	errFormat := errors.New("repo must look like https://github.com/OWNER/REPO")

	u, err := url.Parse(raw)
	if err != nil {
		return "", errFormat // the parse error would repeat any password in the URL
	}
	if u.User != nil {
		return "", errors.New("repo URL must not contain a username, password or token")
	}
	if u.Scheme != "https" || u.Host != "github.com" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawPath != "" {
		return "", errFormat
	}

	owner, repo, ok := strings.Cut(strings.TrimPrefix(strings.TrimSuffix(u.Path, "/"), "/"), "/")
	repo = strings.TrimSuffix(repo, ".git")
	if !ok || !ownerPattern.MatchString(owner) || !repoPattern.MatchString(repo) || repo == "." || repo == ".." {
		return "", errFormat
	}
	return "https://github.com/" + owner + "/" + repo + ".git", nil
}
