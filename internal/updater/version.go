// Package updater checks GitHub Releases for newer harness-observer builds and
// performs safe, verified in-place upgrades of the binary and its companion
// DuckDB runtime library.
//
// All network requests are anonymous public HTTPS GET calls against GitHub's
// public Releases endpoints; no credentials or local session data are ever read
// or transmitted.
package updater

import (
	"strconv"
	"strings"
)

// SemVer represents a parsed semantic version (vMAJOR.MINOR.PATCH[-PRERELEASE]).
type SemVer struct {
	Major      int
	Minor      int
	Patch      int
	Prerelease string
}

// IsDevVersion reports whether v represents a local development build rather
// than a tagged release.
func IsDevVersion(v string) bool {
	s := strings.TrimSpace(v)
	if s == "" {
		return true
	}
	lower := strings.ToLower(s)
	if lower == "dev" || strings.HasPrefix(lower, "dev+") || lower == "(devel)" {
		return true
	}
	// Go pseudo-versions like v0.0.0-20261201010101-abcdef123456 are dev builds.
	if strings.HasPrefix(lower, "v0.0.0-") {
		return true
	}
	return false
}

// ParseSemVer parses a release tag such as "v0.1.9", "0.1.10", or "v1.2.0-rc.1".
func ParseSemVer(raw string) (SemVer, bool) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "v")
	s = strings.TrimPrefix(s, "V")
	if s == "" {
		return SemVer{}, false
	}
	// Drop +build metadata before comparing.
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		s = s[:idx]
	}
	prerelease := ""
	if idx := strings.IndexByte(s, '-'); idx >= 0 {
		prerelease = s[idx+1:]
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return SemVer{}, false
	}
	major, err1 := strconv.Atoi(parts[0])
	minor, err2 := strconv.Atoi(parts[1])
	patch := 0
	var err3 error
	if len(parts) == 3 {
		patch, err3 = strconv.Atoi(parts[2])
	}
	if err1 != nil || err2 != nil || err3 != nil || major < 0 || minor < 0 || patch < 0 {
		return SemVer{}, false
	}
	return SemVer{
		Major:      major,
		Minor:      minor,
		Patch:      patch,
		Prerelease: prerelease,
	}, true
}

// CompareVersions compares two semantic version strings. Returns -1 if a < b,
// 0 if a == b, +1 if a > b, and ok=false if either side is not a valid semver.
func CompareVersions(a, b string) (int, bool) {
	va, okA := ParseSemVer(a)
	vb, okB := ParseSemVer(b)
	if !okA || !okB {
		return 0, false
	}
	if va.Major != vb.Major {
		return cmpInt(va.Major, vb.Major), true
	}
	if va.Minor != vb.Minor {
		return cmpInt(va.Minor, vb.Minor), true
	}
	if va.Patch != vb.Patch {
		return cmpInt(va.Patch, vb.Patch), true
	}
	if va.Prerelease == vb.Prerelease {
		return 0, true
	}
	// A stable release is newer than a prerelease of the same core version.
	if va.Prerelease == "" {
		return 1, true
	}
	if vb.Prerelease == "" {
		return -1, true
	}
	return comparePrerelease(va.Prerelease, vb.Prerelease), true
}

func comparePrerelease(a, b string) int {
	pa := strings.Split(a, ".")
	pb := strings.Split(b, ".")
	n := len(pa)
	if len(pb) < n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		if pa[i] == pb[i] {
			continue
		}
		na, errA := strconv.Atoi(pa[i])
		nb, errB := strconv.Atoi(pb[i])
		switch {
		case errA == nil && errB == nil:
			return cmpInt(na, nb)
		case errA == nil:
			return -1
		case errB == nil:
			return 1
		default:
			if pa[i] < pb[i] {
				return -1
			}
			return 1
		}
	}
	return cmpInt(len(pa), len(pb))
}

func cmpInt(a, b int) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}
