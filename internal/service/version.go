package service

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	alphaRunRe   = regexp.MustCompile(`[a-zA-Z]+`)
	prereleaseRe = regexp.MustCompile(`(?i)alpha|beta|rc|pre`)
)

// VersionCompareOptions controls optional Scoop-compatible version comparison behavior.
type VersionCompareOptions struct {
	UpdateNightly bool
	Now           func() time.Time
}

// CompareVersion compares two Scoop version strings following Scoop's Compare-Version rules.
// It returns -1 if a < b, 0 if a == b, and 1 if a > b.
func CompareVersion(a, b string) int {
	return CompareVersionWithOptions(a, b, VersionCompareOptions{})
}

// CompareVersionWithOptions compares two Scoop version strings with optional settings
// such as UpdateNightly (corresponding to Scoop's UPDATE_NIGHTLY config).
// It returns -1 if a < b, 0 if a == b, and 1 if a > b.
func CompareVersionWithOptions(a, b string, opts VersionCompareOptions) int {
	return compareVersionDelim(a, b, "-", opts, true)
}

func compareVersionDelim(a, b, delim string, opts VersionCompareOptions, topLevel bool) int {
	// Scoop treats '+' as '-' (post-release).
	a = strings.ReplaceAll(a, "+", "-")
	b = strings.ReplaceAll(b, "+", "-")

	if a == b {
		return 0
	}

	partsA := splitVersion(a, delim)
	partsB := splitVersion(b, delim)

	// Nightly versions are equal unless UPDATE_NIGHTLY is enabled.
	if topLevel && len(partsA) > 0 && len(partsB) > 0 &&
		strings.EqualFold(partsA[0].raw, "nightly") &&
		strings.EqualFold(partsB[0].raw, "nightly") {
		if !opts.UpdateNightly {
			return 0
		}
		nowFn := opts.Now
		if nowFn == nil {
			nowFn = time.Now
		}
		todayStr := nowFn().Format("20060102")
		todayNum, _ := strconv.ParseInt(todayStr, 10, 64)
		todayPart := versionPart{raw: todayStr, num: todayNum, isNum: true}

		if len(partsA) < 2 {
			partsA = append(partsA, todayPart)
		}
		if len(partsB) < 2 {
			partsB = append(partsB, todayPart)
		}
		return compareVersionPart(partsA[1], partsB[1])
	}

	maxLen := len(partsA)
	if len(partsB) > maxLen {
		maxLen = len(partsB)
	}

	for i := 0; i < maxLen; i++ {
		// '1.1-alpha' < '1.1', whereas '1.1-1' > '1.1'
		if i >= len(partsA) {
			if prereleaseRe.MatchString(partsB[i].raw) {
				return 1
			}
			return -1
		}
		if i >= len(partsB) {
			if prereleaseRe.MatchString(partsA[i].raw) {
				return -1
			}
			return 1
		}

		// Recurse on '.' then '_' delimiters, matching Scoop's Compare-Version.
		if delim != "." && (strings.Contains(partsA[i].raw, ".") || strings.Contains(partsB[i].raw, ".")) {
			if cmp := compareVersionDelim(partsA[i].raw, partsB[i].raw, ".", opts, false); cmp != 0 {
				return cmp
			}
			continue
		}
		if delim != "_" && (strings.Contains(partsA[i].raw, "_") || strings.Contains(partsB[i].raw, "_")) {
			if cmp := compareVersionDelim(partsA[i].raw, partsB[i].raw, "_", opts, false); cmp != 0 {
				return cmp
			}
			continue
		}

		if cmp := compareVersionPart(partsA[i], partsB[i]); cmp != 0 {
			return cmp
		}
	}

	return 0
}

type versionPart struct {
	raw   string
	num   int64
	isNum bool
}

func splitVersion(v, delim string) []versionPart {
	if v == "" {
		return nil
	}
	separated := alphaRunRe.ReplaceAllStringFunc(v, func(m string) string {
		return delim + m + delim
	})
	rawParts := strings.Split(separated, delim)
	parts := make([]versionPart, 0, len(rawParts))
	for _, p := range rawParts {
		if p == "" {
			continue
		}
		if isAllDigits(p) {
			if n, err := strconv.ParseInt(p, 10, 64); err == nil {
				parts = append(parts, versionPart{raw: p, num: n, isNum: true})
				continue
			}
		}
		parts = append(parts, versionPart{raw: p})
	}
	return parts
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func compareVersionPart(a, b versionPart) int {
	if a.isNum && b.isNum {
		if a.num < b.num {
			return -1
		}
		if a.num > b.num {
			return 1
		}
		return 0
	}
	// Scoop compares mixed/string segments case-insensitively as strings.
	la := strings.ToLower(a.raw)
	lb := strings.ToLower(b.raw)
	if la < lb {
		return -1
	}
	if la > lb {
		return 1
	}
	return 0
}
