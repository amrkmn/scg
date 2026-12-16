package service

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"go.noz.one/scg/internal/git"
	"go.noz.one/scg/internal/install"
	"go.noz.one/scg/internal/known"
	"go.noz.one/scg/internal/scoop"
)

// FoundManifest represents a located manifest file and its parsed content.
type FoundManifest struct {
	Source   string // "installed" or "bucket"
	Scope    scoop.InstallScope
	Bucket   string
	URL      string
	App      string
	FilePath string
	Manifest *scoop.Manifest
}

// InfoFields holds the display-ready information about an app.
type InfoFields struct {
	Name             string
	Version          string
	InstalledVersion string
	LatestVersion    string
	Description      string
	Homepage         string
	License          string
	Source           string
	Deprecated       bool
	ReplacedBy       string
	UpdateAvailable  bool
	InstallDate      time.Time
}

// ManifestService locates and reads Scoop manifest files.
type ManifestService struct {
	ctx AppContext
}

// NewManifestService creates a ManifestService.
func NewManifestService(ctx AppContext) *ManifestService {
	return &ManifestService{ctx: ctx}
}

// FindAllManifests finds all manifests matching the given input ("bucket/app" or "app").
func (s *ManifestService) FindAllManifests(input string) []FoundManifest {
	bucketName, appName := parseBucketAndApp(input)

	var results []FoundManifest

	// Check installed locations.
	for _, paths := range scoop.BothScopes() {
		resolved, err := scoop.ResolveCurrentDir(appName, paths.Scope)
		if err != nil {
			continue
		}
		m, mPath, err := scoop.ReadManifestFromDir(resolved)
		if err != nil {
			continue
		}

		// Determine bucket/url from scoop-install.json (falling back to install.json).
		var bucket, url string
		if info, err := scoop.ReadInstallInfoFromDir(resolved); err == nil {
			bucket = info.Bucket
			url = info.URL
		}

		results = append(results, FoundManifest{
			Source:   "installed",
			Scope:    paths.Scope,
			Bucket:   bucket,
			URL:      url,
			App:      appName,
			FilePath: mPath,
			Manifest: m,
		})
	}

	// Search buckets.
	bucketSvc := &BucketService{ctx: s.ctx}
	allBuckets, _ := bucketSvc.List("")

	for _, b := range allBuckets {
		if bucketName != "" && !strings.EqualFold(b.Name, bucketName) {
			continue
		}
		manifestDir := b.ManifestDir
		mPath := filepath.Join(manifestDir, appName+".json")
		m, err := scoop.ReadManifest(mPath)
		if err != nil {
			continue
		}
		results = append(results, FoundManifest{
			Source:   "bucket",
			Scope:    b.Scope,
			Bucket:   b.Name,
			App:      appName,
			FilePath: mPath,
			Manifest: m,
		})
	}

	return results
}

// FindManifestPair returns the installed and bucket manifests for an app (either may be nil).
// When input is "bucket/app", the bucket result is constrained to that specific bucket.
func (s *ManifestService) FindManifestPair(input string) (installed, bucket *FoundManifest) {
	requestedBucket, _ := parseBucketAndApp(input)
	all := s.FindAllManifests(input)
	bucketCandidates := make([]*FoundManifest, 0)
	for i := range all {
		fm := &all[i]
		if fm.Source == "installed" && installed == nil {
			installed = fm
		} else if fm.Source == "bucket" {
			// If a specific bucket was requested, only accept that one.
			if requestedBucket == "" || strings.EqualFold(fm.Bucket, requestedBucket) {
				bucketCandidates = append(bucketCandidates, fm)
			}
		}
	}
	if len(bucketCandidates) > 0 {
		sort.Slice(bucketCandidates, func(i, j int) bool {
			a, b := bucketCandidates[i], bucketCandidates[j]
			ra, rb := bucketRank(a.Bucket), bucketRank(b.Bucket)
			if ra != rb {
				return ra < rb
			}
			if !strings.EqualFold(a.Bucket, b.Bucket) {
				return strings.ToLower(a.Bucket) < strings.ToLower(b.Bucket)
			}
			// Prefer user scope when both contain same bucket name.
			if a.Scope != b.Scope {
				return a.Scope == scoop.ScopeUser
			}
			return false
		})
		bucket = bucketCandidates[0]
	}
	return
}

// ResolveVersionManifest resolves a manifest for an explicit version request (`app@version`),
// checking bucket HEAD, bucket Git history (when use_git_history is enabled), and finally
// autoupdate template generation. It returns the resolved manifest, raw JSON bytes (when read
// from Git history), whether the manifest is pinned (differs from bucket HEAD), and any error.
func (s *ManifestService) ResolveVersionManifest(bucket *FoundManifest, appName, version string, scope scoop.InstallScope, proxy string) (*scoop.Manifest, []byte, bool, error) {
	if bucket == nil || bucket.Manifest == nil {
		return nil, nil, false, fmt.Errorf("bucket manifest is nil")
	}
	if bucket.Manifest.Version == version {
		return bucket.Manifest, nil, false, nil
	}

	if m, raw, ok := s.FindHistoricalManifestInGit(bucket, version); ok {
		s.ctx.GetLogger().Info(fmt.Sprintf("Found historical manifest for '%s' (%s) in bucket git history", appName, version))
		return m, raw, true, nil
	}

	generated, err := install.GenerateManifestForVersion(bucket.Manifest, appName, version, scope, proxy, s.ctx.GetVerbose())
	if err != nil {
		return nil, nil, false, fmt.Errorf("version %q not found in manifest for %q: %w", version, appName, err)
	}
	return generated, nil, true, nil
}

// FindHistoricalManifestInGit searches the bucket's Git history for an earlier manifest
// version matching requestedVersion, mirroring Scoop v0.6.0's Find-HistoricalManifestInGit.
func (s *ManifestService) FindHistoricalManifestInGit(bucket *FoundManifest, requestedVersion string) (*scoop.Manifest, []byte, bool) {
	if bucket == nil || bucket.Bucket == "" || bucket.FilePath == "" || requestedVersion == "" {
		return nil, nil, false
	}

	if val, ok := NewConfigService(s.ctx).Get("use_git_history"); ok && !configBool(val, true) {
		return nil, nil, false
	}

	bucketRoot := filepath.Join(scoop.ResolvePaths(bucket.Scope).Buckets, bucket.Bucket)
	if !git.IsGitRepo(bucketRoot) {
		return nil, nil, false
	}

	relPath, err := filepath.Rel(bucketRoot, bucket.FilePath)
	if err != nil || strings.HasPrefix(relPath, "..") {
		return nil, nil, false
	}
	relPath = filepath.ToSlash(relPath)

	candidatePaths := []string{relPath}
	if strings.HasPrefix(relPath, "bucket/") {
		candidatePaths = append(candidatePaths, strings.TrimPrefix(relPath, "bucket/"))
	}

	tryReadVersionAtRef := func(ref string) (*scoop.Manifest, []byte, bool) {
		for _, p := range candidatePaths {
			data, err := git.ShowFileAtRef(bucketRoot, ref, p)
			if err != nil {
				continue
			}
			m, err := scoop.ParseManifestBytes(data)
			if err == nil && m.Version == requestedVersion {
				return m, data, true
			}
		}
		return nil, nil, false
	}

	// HEAD fast-path.
	if m, data, ok := tryReadVersionAtRef("HEAD"); ok {
		return m, data, true
	}

	// Pickaxe -G regex search; falls back to -S literal search.
	const maxCommits = 5
	pattern := "version.: ." + regexp.QuoteMeta(requestedVersion) + "[^a-zA-Z0-9._+-]"
	commits, _ := git.LogCommitsForPathRegex(bucketRoot, relPath, pattern, maxCommits)
	if len(commits) == 0 {
		commits, _ = git.LogCommitsForPathString(bucketRoot, relPath, requestedVersion, maxCommits)
	}

	for _, h := range commits {
		for _, spec := range []string{h + "^", h} {
			if m, data, ok := tryReadVersionAtRef(spec); ok {
				return m, data, true
			}
		}
	}

	return nil, nil, false
}

func configBool(v any, defaultValue bool) bool {
	switch val := v.(type) {
	case bool:
		return val
	case string:
		switch strings.ToLower(strings.TrimSpace(val)) {
		case "true":
			return true
		case "false":
			return false
		default:
			return defaultValue
		}
	case float64:
		return val != 0
	case int:
		return val != 0
	case int64:
		return val != 0
	default:
		return defaultValue
	}
}

func bucketRank(name string) int {
	knownOrder := known.GetAllKnownBuckets()
	for i, b := range knownOrder {
		if strings.EqualFold(b.Name, name) {
			return i
		}
	}
	return len(knownOrder) + 100
}

// ReadManifestFields extracts InfoFields from a single FoundManifest.
func (s *ManifestService) ReadManifestFields(appName string, fm *FoundManifest) InfoFields {
	if fm == nil {
		return InfoFields{Name: appName}
	}
	fields := InfoFields{
		Name:        appName,
		Version:     fm.Manifest.Version,
		Description: fm.Manifest.Description,
		Homepage:    fm.Manifest.Homepage,
		License:     formatLicense(fm.Manifest.License),
		Source:      fm.Bucket,
	}
	if fm.Manifest.Deprecated != nil {
		fields.Deprecated = true
		if s, ok := fm.Manifest.Deprecated.(string); ok {
			fields.ReplacedBy = s
		}
	}
	return fields
}

// ReadManifestPair merges installed + bucket manifest data into InfoFields.
// When a specific bucket is requested (bucket != nil), it is used as the
// primary source for display fields; installed only contributes version/date.
func (s *ManifestService) ReadManifestPair(input string, installed, bucket *FoundManifest) InfoFields {
	_, appName := parseBucketAndApp(input)
	if installed == nil && bucket == nil {
		return InfoFields{Name: appName}
	}

	// Prefer bucket as primary when it exists (caller already filtered it to
	// the requested bucket); fall back to installed if no bucket result.
	var primary *FoundManifest
	if bucket != nil {
		primary = bucket
	} else {
		primary = installed
	}

	fields := s.ReadManifestFields(appName, primary)

	if installed != nil {
		fields.InstalledVersion = installed.Manifest.Version
	}
	if bucket != nil {
		fields.LatestVersion = bucket.Manifest.Version
	}

	if fields.InstalledVersion != "" && fields.LatestVersion != "" {
		fields.UpdateAvailable = compareVersionArrays(
			parseVersionString(fields.InstalledVersion),
			parseVersionString(fields.LatestVersion),
		) < 0
	}

	// Install date from installed app's current dir mtime.
	if installed != nil {
		if fi, err := os.Stat(filepath.Dir(installed.FilePath)); err == nil {
			fields.InstallDate = fi.ModTime()
		}
	}

	return fields
}

// parseBucketAndApp splits "bucket/app" into (bucket, app); plain "app" returns ("", app).
func parseBucketAndApp(input string) (bucket, app string) {
	parts := strings.SplitN(input, "/", 2)
	if len(parts) == 2 {
		return parts[0], parts[1]
	}
	return "", input
}

// formatLicense converts a license field (string or map) into a display string.
func formatLicense(license any) string {
	if license == nil {
		return ""
	}
	switch v := license.(type) {
	case string:
		return v
	case map[string]any:
		id, _ := v["identifier"].(string)
		url, _ := v["url"].(string)
		if url != "" {
			return fmt.Sprintf("%s (%s)", id, url)
		}
		return id
	}
	return fmt.Sprintf("%v", license)
}
