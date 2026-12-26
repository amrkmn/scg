package service

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"go.noz.one/scg/internal/install"
	"go.noz.one/scg/internal/scoop"
	"go.noz.one/scg/internal/utils"
)

// AppContext is a minimal interface for what services need from app.Context.
// This avoids circular imports between app and service packages.
type AppContext interface {
	GetLogger() Logger
	GetVerbose() bool
}

// Logger is the subset of app.Logger used by services.
type Logger interface {
	Log(msg string)
	Info(msg string)
	Success(msg string)
	Warn(msg string)
	Error(msg string)
	Verbose(msg string)
	Header(msg string)
	Detail(msg string)
	Done(subject, detail string)
	Skip(subject, detail string)
	Dry(subject, detail string)
	Newline()
}

// InstalledApp holds information about a single installed Scoop application.
type InstalledApp struct {
	Name        string
	Scope       scoop.InstallScope
	AppDir      string
	CurrentPath string
	Version     string
	Bucket      string
	URL         string
	Updated     time.Time
	Held        bool
}

// appsCache is the module-level cache for ListInstalled.
var appsCache struct {
	mu      sync.Mutex
	entries []InstalledApp
	expiry  time.Time
}

const appsCacheTTL = 30 * time.Second

// AppsService provides operations on installed Scoop applications.
type AppsService struct {
	ctx AppContext
}

// NewAppsService creates an AppsService.
func NewAppsService(ctx AppContext) *AppsService {
	return &AppsService{ctx: ctx}
}

// ListInstalled returns all installed apps, optionally filtered by name substring.
// Results are cached for 30 seconds.
func (s *AppsService) ListInstalled(filter string) ([]InstalledApp, error) {
	appsCache.mu.Lock()
	if time.Now().Before(appsCache.expiry) && filter == "" {
		result := make([]InstalledApp, len(appsCache.entries))
		copy(result, appsCache.entries)
		appsCache.mu.Unlock()
		return result, nil
	}
	appsCache.mu.Unlock()

	var all []InstalledApp
	var errors []error
	for _, paths := range scoop.BothScopes() {
		apps, err := scanAppsDir(paths, s.ctx)
		if err != nil {
			if s.ctx.GetVerbose() {
				s.ctx.GetLogger().Warn(fmt.Sprintf("Failed to scan %s scope: %v", paths.Scope, err))
			}
			errors = append(errors, fmt.Errorf("%s: %w", paths.Scope, err))
			continue
		}
		all = append(all, apps...)
	}

	// If we got no apps but had errors, propagate the first error
	if len(all) == 0 && len(errors) > 0 {
		return nil, errors[0]
	}

	// Sort: name ascending, user scope before global.
	sort.Slice(all, func(i, j int) bool {
		if all[i].Name != all[j].Name {
			return all[i].Name < all[j].Name
		}
		return all[i].Scope == scoop.ScopeUser
	})

	// Cache unfiltered results.
	if filter == "" {
		appsCache.mu.Lock()
		appsCache.entries = all
		appsCache.expiry = time.Now().Add(appsCacheTTL)
		appsCache.mu.Unlock()
		return all, nil
	}

	// Apply filter with regex support (Scoop-compatible). Falls back to substring match
	// if the filter string is not a valid regex.
	var filtered []InstalledApp
	var re *regexp.Regexp
	if compiled, compileErr := regexp.Compile(filter); compileErr == nil {
		re = compiled
	}
	lf := strings.ToLower(filter)
	for _, a := range all {
		if re != nil && re.MatchString(a.Name) {
			filtered = append(filtered, a)
		} else if re == nil && utils.ContainsFoldFast(a.Name, lf) {
			filtered = append(filtered, a)
		}
	}
	return filtered, nil
}

// GetAppPrefix returns the resolved path of the app's current/ directory.
func (s *AppsService) GetAppPrefix(name string, scope scoop.InstallScope) (string, error) {
	paths := scoop.ResolvePaths(scope)
	currentLink := filepath.Join(paths.Apps, name, "current")
	resolved, err := os.Readlink(currentLink)
	if err != nil {
		return "", err
	}
	return resolved, nil
}

// GetInstalledApp returns metadata for a specific installed app in the given scope.
func (s *AppsService) GetInstalledApp(name string, scope scoop.InstallScope) (*InstalledApp, error) {
	paths := scoop.ResolvePaths(scope)
	currentLink := filepath.Join(paths.Apps, name, "current")
	resolved, err := os.Readlink(currentLink)
	if err != nil {
		return nil, err
	}

	app := &InstalledApp{
		Name:        name,
		Scope:       scope,
		AppDir:      filepath.Join(paths.Apps, name),
		CurrentPath: resolved,
		Version:     filepath.Base(resolved),
	}

	if info, err := scoop.ReadInstallInfoFromDir(resolved); err == nil {
		app.Bucket = info.Bucket
		app.URL = info.URL
		app.Held = info.Hold
	}

	if fi, err := os.Stat(resolved); err == nil {
		app.Updated = fi.ModTime()
	}

	return app, nil
}

// SetHold sets or removes the hold flag on an installed app.
func (s *AppsService) SetHold(name string, scope scoop.InstallScope, hold bool) error {
	paths := scoop.ResolvePaths(scope)
	currentLink := filepath.Join(paths.Apps, name, "current")
	resolved, err := os.Readlink(currentLink)
	if err != nil {
		return err
	}

	info, err := scoop.ReadInstallInfoFromDir(resolved)
	if err != nil {
		return err
	}

	installPath := filepath.Join(resolved, scoop.InstallInfoFilename)
	return install.WriteInstallInfo(installPath, &install.InstallInfo{
		Architecture: info.Architecture,
		Bucket:       info.Bucket,
		Hold:         hold,
		URL:          info.URL,
	})
}

// InvalidateCache clears the apps cache.
func (s *AppsService) InvalidateCache() {
	appsCache.mu.Lock()
	appsCache.expiry = time.Time{}
	appsCache.mu.Unlock()
}

// ListForStatus returns all app entries across both scopes, including apps whose
// installation failed (missing or broken current/ junction).
func (s *AppsService) ListForStatus() ([]InstalledApp, error) {
	var all []InstalledApp
	var errors []error
	for _, paths := range scoop.BothScopes() {
		apps, err := scanAppsDirForStatus(paths)
		if err != nil {
			if s.ctx.GetVerbose() {
				s.ctx.GetLogger().Warn(fmt.Sprintf("Failed to scan %s scope: %v", paths.Scope, err))
			}
			errors = append(errors, fmt.Errorf("%s: %w", paths.Scope, err))
			continue
		}
		all = append(all, apps...)
	}

	if len(all) == 0 && len(errors) > 0 {
		return nil, errors[0]
	}

	sort.Slice(all, func(i, j int) bool {
		if all[i].Name != all[j].Name {
			return all[i].Name < all[j].Name
		}
		return all[i].Scope == scoop.ScopeUser
	})
	return all, nil
}

// scanAppsDirForStatus reads all app directories in a scope, preserving apps with
// missing or broken current/ junctions as failed entries (empty CurrentPath/Version).
func scanAppsDirForStatus(paths scoop.ScoopPaths) ([]InstalledApp, error) {
	entries, err := os.ReadDir(paths.Apps)
	if err != nil {
		return nil, err
	}

	var apps []InstalledApp
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if name == "scoop" {
			continue
		}
		app, err := readAppInfo(name, paths)
		if err != nil {
			apps = append(apps, InstalledApp{
				Name:   name,
				Scope:  paths.Scope,
				AppDir: filepath.Join(paths.Apps, name),
			})
			continue
		}
		if _, statErr := os.Stat(app.CurrentPath); statErr != nil {
			app.CurrentPath = ""
			app.Version = ""
		}
		apps = append(apps, app)
	}
	return apps, nil
}

// scanAppsDir reads all installed apps in a single scope's apps directory.
func scanAppsDir(paths scoop.ScoopPaths, ctx AppContext) ([]InstalledApp, error) {
	entries, err := os.ReadDir(paths.Apps)
	if err != nil {
		return nil, err
	}

	var apps []InstalledApp
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if name == "scoop" {
			continue // skip scoop itself
		}
		app, err := readAppInfo(name, paths)
		if err != nil {
			// Log verbose warning but continue scanning other apps
			if ctx.GetVerbose() {
				ctx.GetLogger().Warn(fmt.Sprintf("Failed to read app info for %s: %v", name, err))
			}
			continue
		}
		apps = append(apps, app)
	}
	return apps, nil
}

// readAppInfo reads metadata for a single installed app.
func readAppInfo(name string, paths scoop.ScoopPaths) (InstalledApp, error) {
	app := InstalledApp{Name: name, Scope: paths.Scope, AppDir: filepath.Join(paths.Apps, name)}

	// Resolve current/ junction/symlink.
	currentLink := filepath.Join(paths.Apps, name, "current")
	resolved, err := os.Readlink(currentLink)
	if err != nil {
		return app, err
	}
	app.CurrentPath = resolved
	app.Version = filepath.Base(resolved)

	// Read scoop-install.json (falling back to legacy install.json).
	if info, err := scoop.ReadInstallInfoFromDir(resolved); err == nil {
		app.Bucket = info.Bucket
		app.URL = info.URL
		app.Held = info.Hold
	}

	// Read mtime of the version directory.
	if fi, err := os.Stat(resolved); err == nil {
		app.Updated = fi.ModTime()
	}

	return app, nil
}
