package core

import (
	"fmt"
	"regexp"
)

var (
	profileRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	fieldRe   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*$`)
)

// ValidateProfile checks a profile name before it is used in a path.
func ValidateProfile(p string) error {
	if !profileRe.MatchString(p) {
		return fmt.Errorf("invalid profile name %q", p)
	}
	return nil
}

// ValidateField checks a field name before it is used in a path.
func ValidateField(f string) error {
	if !fieldRe.MatchString(f) {
		return fmt.Errorf("invalid field name %q", f)
	}
	return nil
}

// Path builds a kv file path. Callers must validate both arguments first.
func Path(profile, field string) string {
	return profile + "." + field + ".coffer"
}

// MetaPath builds the meta file path.
func MetaPath(profile string) string {
	return profile + ".meta"
}
