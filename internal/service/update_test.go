package service

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"go.noz.one/scg/internal/scoop"
)

func TestBulkUpdateTargetsForScope(t *testing.T) {
	installed := []InstalledApp{
		{Name: "git", Scope: scoop.ScopeUser},
		{Name: "7zip", Scope: scoop.ScopeGlobal},
		{Name: "curl", Scope: scoop.ScopeUser},
	}

	userTargets := bulkUpdateTargetsForScope(installed, "")
	if got, want := appNames(userTargets), []string{"git", "curl"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("bulkUpdateTargetsForScope(user) = %v, want %v", got, want)
	}

	globalTargets := bulkUpdateTargetsForScope(installed, scoop.ScopeGlobal)
	if got, want := appNames(globalTargets), []string{"7zip"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("bulkUpdateTargetsForScope(global) = %v, want %v", got, want)
	}
}

func TestFilterBulkUpdateCandidates_SkipsHeldAndNonOutdated(t *testing.T) {
	targets := []InstalledApp{
		{Name: "git", Scope: scoop.ScopeUser},
		{Name: "7zip", Scope: scoop.ScopeUser},
		{Name: "nodejs", Scope: scoop.ScopeUser},
		{Name: "python", Scope: scoop.ScopeUser},
	}

	statusResults := []AppStatusResult{
		{Name: "git", Scope: scoop.ScopeUser, Installed: "1.0", Latest: "2.0", Outdated: true},
		{Name: "7zip", Scope: scoop.ScopeUser, Installed: "1.0", Latest: "2.0", Outdated: true, Held: true},
		{Name: "nodejs", Scope: scoop.ScopeUser, Failed: true},
		{Name: "python", Scope: scoop.ScopeUser, MissingDeps: []string{"vcredist"}},
	}

	filtered, held := filterBulkUpdateCandidates(targets, updateNeedsAttentionMap(statusResults, false))
	if got, want := appNames(filtered), []string{"git"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("filterBulkUpdateCandidates() filtered = %v, want %v", got, want)
	}
	if len(held) != 1 || held[0].Name != "7zip" {
		t.Fatalf("filterBulkUpdateCandidates() held = %#v, want only 7zip", held)
	}
	for _, app := range filtered {
		if app.Name == "nodejs" || app.Name == "python" {
			t.Fatalf("unexpected repair-style bulk update candidate: %s", app.Name)
		}
	}
	for _, sr := range held {
		if sr.Name == "nodejs" || sr.Name == "python" {
			t.Fatalf("unexpected held result: %#v", sr)
		}
	}
}

func appNames(apps []InstalledApp) []string {
	names := make([]string, 0, len(apps))
	for _, app := range apps {
		names = append(names, app.Name)
	}
	return names
}

func TestResolveUpdateManifest_PinBreakingAndLocalManifest(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("USERPROFILE", tmpHome)

	bucketDir := filepath.Join(tmpHome, "scoop", "buckets", "main", "bucket")
	if err := os.MkdirAll(bucketDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bucketDir, "demo.json"), []byte(`{"version":"2.0.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	userManifestPath := scoop.UserManifestPath("demo")
	if err := os.MkdirAll(filepath.Dir(userManifestPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(userManifestPath, []byte(`{"version":"1.0.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	localManifestPath := filepath.Join(tmpHome, "local-demo.json")
	if err := os.WriteFile(localManifestPath, []byte(`{"version":"1.5.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	svc := NewUpdateService(noopAppContext{})

	t.Run("non-forced update keeps pin", func(t *testing.T) {
		m, bucketName, url, err := svc.resolveUpdateManifest(InstalledApp{
			Name:    "demo",
			Scope:   scoop.ScopeUser,
			Version: "1.0.0",
			URL:     userManifestPath,
		}, false)
		if err != nil {
			t.Fatalf("resolveUpdateManifest error: %v", err)
		}
		if m.Version != "1.0.0" || bucketName != "" || url != userManifestPath {
			t.Fatalf("got (ver=%q, bucket=%q, url=%q), want (1.0.0, '', %q)", m.Version, bucketName, url, userManifestPath)
		}
	})

	t.Run("forced update breaks pin to bucket HEAD", func(t *testing.T) {
		m, bucketName, url, err := svc.resolveUpdateManifest(InstalledApp{
			Name:    "demo",
			Scope:   scoop.ScopeUser,
			Version: "1.0.0",
			URL:     userManifestPath,
		}, true)
		if err != nil {
			t.Fatalf("resolveUpdateManifest error: %v", err)
		}
		if m.Version != "2.0.0" || bucketName != "main" || url != "" {
			t.Fatalf("got (ver=%q, bucket=%q, url=%q), want (2.0.0, 'main', '')", m.Version, bucketName, url)
		}
	})

	t.Run("local manifest path update reads local file", func(t *testing.T) {
		m, bucketName, url, err := svc.resolveUpdateManifest(InstalledApp{
			Name:    "local-demo",
			Scope:   scoop.ScopeUser,
			Version: "1.0.0",
			URL:     localManifestPath,
		}, false)
		if err != nil {
			t.Fatalf("resolveUpdateManifest error: %v", err)
		}
		if m.Version != "1.5.0" || bucketName != "" || url != localManifestPath {
			t.Fatalf("got (ver=%q, bucket=%q, url=%q), want (1.5.0, '', %q)", m.Version, bucketName, url, localManifestPath)
		}
	})
}
