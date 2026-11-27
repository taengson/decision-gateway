package config

import (
	"errors"
	"net/url"
	"strings"
)

// EntryPath is relative to the configured upstream base, and never carries
// query strings or credentials. Existing mappings without it keep their meaning.
func ValidateEntryPath(path, kind string) error {
	if path == "" {
		return nil
	}
	if kind == "api" || (kind != "" && kind != "web") || len(path) > 2048 || !strings.HasPrefix(path, "/") || strings.ContainsAny(path, "?#") {
		return errors.New("invalid web entry path")
	}
	u, err := url.Parse(path)
	if err != nil || u.Host != "" || u.Scheme != "" || u.Opaque != "" || ValidatePath(u.EscapedPath()) != nil {
		return errors.New("invalid web entry path")
	}
	return nil
}

func WebEntryURL(base *url.URL, entry string) (*url.URL, error) {
	if err := ValidateEntryPath(entry, "web"); err != nil {
		return nil, err
	}
	u := *base
	if entry != "" {
		e, _ := url.Parse(entry)
		u.Path = strings.TrimSuffix(base.Path, "/") + e.Path
		u.RawPath = strings.TrimSuffix(base.EscapedPath(), "/") + e.EscapedPath()
	}
	if u.Path == "" {
		u.Path = "/"
	}
	return &u, nil
}
