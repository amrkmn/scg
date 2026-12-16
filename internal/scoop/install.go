package scoop

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

const (
	// InstallInfoFilename is the Scoop v0.6.0+ install metadata filename.
	InstallInfoFilename = "scoop-install.json"
	// LegacyInstallInfoFilename is the pre-0.6.0 install metadata filename.
	LegacyInstallInfoFilename = "install.json"
)

// InstallInfo represents the scoop-install.json (or legacy install.json) file
// stored in each app's version directory.
type InstallInfo struct {
	Architecture string `json:"architecture"`
	Bucket       string `json:"bucket"`
	Hold         bool   `json:"hold,omitempty"`
	URL          string `json:"url"`
}

// ResolveInstallInfoPath returns the path to the install metadata file in dir,
// preferring scoop-install.json and falling back to legacy install.json.
func ResolveInstallInfoPath(dir string) string {
	newPath := filepath.Join(dir, InstallInfoFilename)
	if _, err := os.Stat(newPath); err == nil {
		return newPath
	}
	legacyPath := filepath.Join(dir, LegacyInstallInfoFilename)
	if _, err := os.Stat(legacyPath); err == nil {
		return legacyPath
	}
	return newPath
}

// ReadInstallInfoFromDir reads install metadata from dir, preferring
// scoop-install.json and falling back to legacy install.json only if missing.
func ReadInstallInfoFromDir(dir string) (*InstallInfo, error) {
	newPath := filepath.Join(dir, InstallInfoFilename)
	info, err := ReadInstallInfo(newPath)
	if err == nil || !errors.Is(err, os.ErrNotExist) {
		return info, err
	}
	return ReadInstallInfo(filepath.Join(dir, LegacyInstallInfoFilename))
}

// ReadInstallInfo reads and parses an install metadata file from disk.
// If the bucket field is absent, it is derived from the url field path.
func ReadInstallInfo(path string) (*InstallInfo, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var info InstallInfo
	if err := json.Unmarshal(data, &info); err != nil {
		return nil, err
	}
	if info.Bucket == "" && info.URL != "" {
		info.Bucket = bucketFromURL(info.URL)
	}
	return &info, nil
}

// bucketFromURL extracts the bucket name from a manifest URL path.
// Scoop stores the manifest path as: ...\buckets\<bucket-name>\bucket\<app>.json
// or ...\buckets\<bucket-name>\<app>.json
func bucketFromURL(url string) string {
	// Normalise to forward slashes for consistent splitting.
	url = filepath.ToSlash(url)
	const marker = "/buckets/"
	idx := strings.Index(strings.ToLower(url), marker)
	if idx == -1 {
		return ""
	}
	rest := url[idx+len(marker):]
	// rest is now "<bucket-name>/bucket/<app>.json" or "<bucket-name>/<app>.json"
	parts := strings.SplitN(rest, "/", 2)
	return parts[0]
}
