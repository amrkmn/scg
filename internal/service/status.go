package service

import (
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"go.noz.one/scg/internal/scoop"
)

// AppStatusResult holds the update status for a single installed application.
type AppStatusResult struct {
	Name        string
	Scope       scoop.InstallScope
	Installed   string
	Latest      string
	Outdated    bool
	Failed      bool
	Held        bool
	Deprecated  bool
	Removed     bool
	MissingDeps []string
}

type statusConfig struct {
	updateNightly bool
	forceUpdate   bool
}

// StatusService checks the update status of installed apps.
type StatusService struct {
	ctx           AppContext
	installedSet  map[string]bool
	installedOnce sync.Once
}

// NewStatusService creates a StatusService.
func NewStatusService(ctx AppContext) *StatusService {
	return &StatusService{ctx: ctx}
}

func (s *StatusService) loadStatusConfig() statusConfig {
	cfgSvc := NewConfigService(s.ctx)
	var cfg statusConfig
	if v, ok := cfgSvc.Get("update_nightly"); ok {
		if b, ok := v.(bool); ok {
			cfg.updateNightly = b
		}
	}
	if v, ok := cfgSvc.Get("force_update"); ok {
		if b, ok := v.(bool); ok {
			cfg.forceUpdate = b
		}
	}
	return cfg
}

// CheckStatus checks all given apps against available buckets concurrently.
// onProgress is called after each app is processed.
func (s *StatusService) CheckStatus(apps []InstalledApp, buckets []BucketInfo, onProgress func()) []AppStatusResult {
	if len(apps) == 0 {
		return nil
	}

	cfg := s.loadStatusConfig()

	ch := make(chan AppStatusResult, len(apps))
	var wg sync.WaitGroup

	for _, app := range apps {
		wg.Add(1)
		go func(a InstalledApp) {
			defer wg.Done()
			result := s.checkAppWithConfig(a, buckets, cfg)
			if onProgress != nil {
				onProgress()
			}
			ch <- result
		}(app)
	}

	go func() {
		wg.Wait()
		close(ch)
	}()

	var results []AppStatusResult
	for r := range ch {
		results = append(results, r)
	}
	return results
}

func (s *StatusService) checkApp(app InstalledApp, buckets []BucketInfo) AppStatusResult {
	return s.checkAppWithConfig(app, buckets, s.loadStatusConfig())
}

func (s *StatusService) checkAppWithConfig(app InstalledApp, buckets []BucketInfo, cfg statusConfig) AppStatusResult {
	result := AppStatusResult{
		Name:      app.Name,
		Scope:     app.Scope,
		Installed: app.Version,
		Held:      app.Held,
	}

	if app.CurrentPath == "" || app.Version == "" {
		result.Failed = true
		return result
	}

	manifest, deprecated := s.resolveStatusManifest(app, buckets)
	result.Deprecated = deprecated
	if manifest == nil {
		result.Removed = true
		return result
	}

	result.Latest = manifest.Version
	if result.Latest != "" {
		cmp := CompareVersionWithOptions(app.Version, result.Latest, VersionCompareOptions{
			UpdateNightly: cfg.updateNightly,
		})
		if cfg.forceUpdate {
			result.Outdated = cmp != 0
		} else {
			result.Outdated = cmp < 0
		}
	}

	// Check missing dependencies from the resolved manifest.
	result.MissingDeps = s.findMissingDepsFromManifest(manifest)

	return result
}

// resolveStatusManifest resolves the authoritative manifest for an installed app,
// matching Scoop's manifest($app, $bucket, $url) semantics:
//   - If app.Bucket is set, only that bucket is checked (never other buckets), and
//     <bucket>/deprecated is checked for deprecation.
//   - Otherwise, if app.URL is set, the URL or local file path is read directly.
//   - Otherwise, no manifest can be resolved (manifest removed).
func (s *StatusService) resolveStatusManifest(app InstalledApp, buckets []BucketInfo) (*scoop.Manifest, bool) {
	if app.Bucket != "" {
		for _, b := range buckets {
			if !strings.EqualFold(b.Name, app.Bucket) {
				continue
			}
			deprecated := isDeprecatedInBucket(b.Path, app.Name)
			manifestPath := filepath.Join(b.ManifestDir, app.Name+".json")
			m, err := scoop.ReadManifest(manifestPath)
			if err != nil {
				return nil, deprecated
			}
			return m, deprecated
		}
		return nil, false
	}

	if app.URL != "" {
		m, err := readManifestFromURLOrPath(app.URL)
		if err != nil {
			return nil, false
		}
		return m, false
	}

	return nil, false
}

// isDeprecatedInBucket checks whether <bucketRoot>/deprecated contains <appName>.json
// (directly or in a subdirectory), matching Scoop's app_status deprecation check.
func isDeprecatedInBucket(bucketRoot, appName string) bool {
	if bucketRoot == "" {
		return false
	}
	deprecatedDir := filepath.Join(bucketRoot, "deprecated")
	fi, err := os.Stat(deprecatedDir)
	if err != nil || !fi.IsDir() {
		return false
	}
	target := appName + ".json"
	if _, err := os.Stat(filepath.Join(deprecatedDir, target)); err == nil {
		return true
	}
	found := false
	_ = filepath.WalkDir(deprecatedDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if strings.EqualFold(d.Name(), target) {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	return found
}

func (s *StatusService) getInstalledSet() map[string]bool {
	s.installedOnce.Do(func() {
		appsSvc := &AppsService{ctx: s.ctx}
		installed, err := appsSvc.ListInstalled("")
		if err == nil {
			s.installedSet = make(map[string]bool, len(installed))
			for _, a := range installed {
				s.installedSet[strings.ToLower(a.Name)] = true
			}
		} else {
			s.installedSet = make(map[string]bool)
		}
	})
	return s.installedSet
}

// findMissingDepsFromManifest checks whether the manifest's dependencies are installed.
func (s *StatusService) findMissingDepsFromManifest(manifest *scoop.Manifest) []string {
	if manifest == nil {
		return nil
	}
	depends := toStringSlice(manifest.Depends)
	if len(depends) == 0 {
		return nil
	}

	installedSet := s.getInstalledSet()

	var missing []string
	for _, dep := range depends {
		// deps can be "bucket/app" format — strip bucket prefix.
		parts := strings.SplitN(dep, "/", 2)
		depName := parts[len(parts)-1]
		if !installedSet[strings.ToLower(depName)] {
			missing = append(missing, depName)
		}
	}
	return missing
}

// toStringSlice converts an any (string or []any of strings) to []string.
func toStringSlice(v any) []string {
	if v == nil {
		return nil
	}
	switch val := v.(type) {
	case string:
		if val == "" {
			return nil
		}
		return []string{val}
	case []any:
		out := make([]string, 0, len(val))
		for _, item := range val {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	case []string:
		return val
	}
	return nil
}

// GetInstalledAppsForScope returns installed apps filtered to a specific scope.
func GetInstalledAppsForScope(apps []InstalledApp, scope scoop.InstallScope) []InstalledApp {
	var out []InstalledApp
	for _, a := range apps {
		if a.Scope == scope {
			out = append(out, a)
		}
	}
	return out
}

// ExistsInBuckets checks if an app manifest exists in any of the given buckets.
func ExistsInBuckets(appName string, buckets []BucketInfo) bool {
	for _, b := range buckets {
		manifestDir := b.ManifestDir
		if _, err := os.Stat(filepath.Join(manifestDir, appName+".json")); err == nil {
			return true
		}
	}
	return false
}

func isRemoteManifestURL(source string) bool {
	lower := strings.ToLower(strings.TrimSpace(source))
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

func readManifestFromURLOrPath(source string) (*scoop.Manifest, error) {
	if isRemoteManifestURL(source) {
		client := &http.Client{Timeout: 10 * time.Second}
		resp, err := client.Get(source)
		if err != nil {
			return nil, err
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, resp.Status)
		}
		data, err := io.ReadAll(resp.Body)
		if err != nil {
			return nil, err
		}
		return scoop.ParseManifestBytes(data)
	}
	return scoop.ReadManifest(source)
}
