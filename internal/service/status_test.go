package service

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"go.noz.one/scg/internal/scoop"
)

func TestCompareVersion(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"1.0.0", "1.0.0", 0},
		{"1.0.0", "2.0.0", -1},
		{"2.0.0", "1.0.0", 1},
		{"1.2.0", "1.3.0", -1},
		{"1.2.3", "1.2.4", -1},
		{"1.2.3.4", "1.2.3.5", -1},
		{"1.2.3.4.5", "1.2.3.4.6", -1},
		{"10.0.0", "9.9.9", 1},
		{"2024.01.02", "2024.01.03", -1},
		// Pre-release ordering (matches Scoop's Compare-Version)
		{"1.2.3-alpha", "1.2.3", -1},
		{"1.2.3-beta", "1.2.3", -1},
		{"1.2.3-rc1", "1.2.3", -1},
		{"1.2.3-pre1", "1.2.3", -1},
		{"1.2.3", "1.2.3-beta", 1},
		{"1.2.3-alpha", "1.2.3-beta", -1},
		{"1.2.3-rc1", "1.2.3-rc2", -1},
		{"1.2.3-rc2", "1.2.3-rc10", -1},
		// Post-release '+' treated as '-' and non-prerelease suffix > base
		{"1.0.0", "1.0.0+1", -1},
		{"1.0.0+1", "1.0.0+2", -1},
		{"1.0.0", "1.0.0-1", -1},
		// Letter suffixes and prefixes
		{"1.2.3a", "1.2.3b", -1},
		{"v1.2.3", "v1.2.4", -1},
		// Underscore delimiters
		{"1_2_3", "1_2_4", -1},
		{"1.0_1", "1.0_2", -1},
		// Nightly versions are equal by default
		{"nightly-20260101", "nightly", 0},
		{"nightly-20260101", "nightly-20261226", 0},
	}

	for _, tt := range tests {
		got := CompareVersion(tt.a, tt.b)
		if got != tt.want {
			t.Errorf("CompareVersion(%q, %q) = %d, want %d", tt.a, tt.b, got, tt.want)
		}
	}
}

func TestCompareVersionWithOptions_UpdateNightly(t *testing.T) {
	fixedNow := func() time.Time {
		return time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	}
	opts := VersionCompareOptions{UpdateNightly: true, Now: fixedNow}

	if got := CompareVersionWithOptions("nightly-20261225", "nightly", opts); got != -1 {
		t.Fatalf("expected older nightly to be < today's nightly, got %d", got)
	}
	if got := CompareVersionWithOptions("nightly-20261226", "nightly", opts); got != 0 {
		t.Fatalf("expected today's nightly to equal nightly, got %d", got)
	}
	if got := CompareVersionWithOptions("nightly-20261227", "nightly", opts); got != 1 {
		t.Fatalf("expected future nightly to be > today's nightly, got %d", got)
	}
}

func TestToStringSlice(t *testing.T) {
	tests := []struct {
		input any
		want  []string
	}{
		{nil, nil},
		{"single", []string{"single"}},
		{"", nil}, // Empty string returns nil
		{[]any{"a", "b", "c"}, []string{"a", "b", "c"}},
		{[]string{"x", "y"}, []string{"x", "y"}},
		{123, nil},                             // Non-string types return nil
		{[]any{123, "test"}, []string{"test"}}, // Non-strings in array are skipped
	}

	for _, tt := range tests {
		got := toStringSlice(tt.input)
		if len(got) != len(tt.want) {
			t.Errorf("toStringSlice(%v) = %v, want %v", tt.input, got, tt.want)
			continue
		}
		for i := range got {
			if got[i] != tt.want[i] {
				t.Errorf("toStringSlice(%v) = %v, want %v", tt.input, got, tt.want)
				break
			}
		}
	}
}

func TestStatus_BucketScopedLookup(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("USERPROFILE", tmpHome)

	gamesRoot := filepath.Join(tmpHome, "scoop", "buckets", "games")
	gamesBucketDir := filepath.Join(gamesRoot, "bucket")
	extrasRoot := filepath.Join(tmpHome, "scoop", "buckets", "extras")
	extrasBucketDir := filepath.Join(extrasRoot, "bucket")

	for _, dir := range []string{gamesBucketDir, extrasBucketDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// games has cemu 2.6; extras has cemu 3.0.2
	if err := os.WriteFile(filepath.Join(gamesBucketDir, "cemu.json"), []byte(`{"version":"2.6"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(extrasBucketDir, "cemu.json"), []byte(`{"version":"3.0.2"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	buckets := []BucketInfo{
		{Name: "extras", Path: extrasRoot, ManifestDir: extrasBucketDir},
		{Name: "games", Path: gamesRoot, ManifestDir: gamesBucketDir},
	}

	svc := NewStatusService(noopAppContext{})

	t.Run("does not cross-check other buckets when installed bucket is set", func(t *testing.T) {
		res := svc.checkApp(InstalledApp{
			Name:        "cemu",
			Scope:       scoop.ScopeUser,
			CurrentPath: filepath.Join(tmpHome, "scoop", "apps", "cemu", "2.6"),
			Version:     "2.6",
			Bucket:      "games",
		}, buckets)
		if res.Latest != "2.6" {
			t.Fatalf("Latest = %q, want 2.6", res.Latest)
		}
		if res.Outdated {
			t.Fatal("expected app up-to-date in its own bucket not to be marked outdated")
		}
		if res.Removed || res.Deprecated {
			t.Fatalf("unexpected flags: removed=%v deprecated=%v", res.Removed, res.Deprecated)
		}
	})

	t.Run("marks removed if missing from installed bucket even if present in another bucket", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(extrasBucketDir, "only-extras.json"), []byte(`{"version":"2.0.0"}`), 0o644); err != nil {
			t.Fatal(err)
		}
		res := svc.checkApp(InstalledApp{
			Name:        "only-extras",
			Scope:       scoop.ScopeUser,
			CurrentPath: filepath.Join(tmpHome, "scoop", "apps", "only-extras", "1.0.0"),
			Version:     "1.0.0",
			Bucket:      "games",
		}, buckets)
		if !res.Removed {
			t.Fatal("expected Removed=true when manifest is absent from installed bucket")
		}
		if res.Outdated {
			t.Fatal("expected Outdated=false when manifest is removed from installed bucket")
		}
	})
}

func TestStatus_DeprecatedAndForceUpdate(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("USERPROFILE", tmpHome)

	mainRoot := filepath.Join(tmpHome, "scoop", "buckets", "main")
	mainBucketDir := filepath.Join(mainRoot, "bucket")
	mainDeprecatedDir := filepath.Join(mainRoot, "deprecated")
	for _, dir := range []string{mainBucketDir, mainDeprecatedDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.WriteFile(filepath.Join(mainDeprecatedDir, "oldapp.json"), []byte(`{"version":"1.0.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mainBucketDir, "downgradeapp.json"), []byte(`{"version":"1.0.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	buckets := []BucketInfo{
		{Name: "main", Path: mainRoot, ManifestDir: mainBucketDir},
	}

	svc := NewStatusService(noopAppContext{})

	t.Run("detects deprecated manifest moved out of bucket/", func(t *testing.T) {
		res := svc.checkApp(InstalledApp{
			Name:        "oldapp",
			Scope:       scoop.ScopeUser,
			CurrentPath: filepath.Join(tmpHome, "scoop", "apps", "oldapp", "1.0.0"),
			Version:     "1.0.0",
			Bucket:      "main",
		}, buckets)
		if !res.Deprecated {
			t.Fatal("expected Deprecated=true")
		}
		if !res.Removed {
			t.Fatal("expected Removed=true when manifest only exists in deprecated/")
		}
	})

	t.Run("force_update marks non-equal versions outdated", func(t *testing.T) {
		cfgSvc := NewConfigService(noopAppContext{})
		if err := cfgSvc.Set("force_update", true); err != nil {
			t.Fatal(err)
		}
		res := svc.checkApp(InstalledApp{
			Name:        "downgradeapp",
			Scope:       scoop.ScopeUser,
			CurrentPath: filepath.Join(tmpHome, "scoop", "apps", "downgradeapp", "2.0.0"),
			Version:     "2.0.0",
			Bucket:      "main",
		}, buckets)
		if !res.Outdated {
			t.Fatal("expected Outdated=true when force_update is enabled and versions differ")
		}
	})
}

func TestListForStatus_IncludesFailedApps(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("USERPROFILE", tmpHome)

	// Create a failed app directory without a current/ junction.
	failedAppDir := filepath.Join(tmpHome, "scoop", "apps", "broken-app", "1.0.0")
	if err := os.MkdirAll(failedAppDir, 0o755); err != nil {
		t.Fatal(err)
	}

	appsSvc := NewAppsService(noopAppContext{})
	apps, err := appsSvc.ListForStatus()
	if err != nil {
		t.Fatalf("ListForStatus error: %v", err)
	}

	var found *InstalledApp
	for i := range apps {
		if apps[i].Name == "broken-app" {
			found = &apps[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("expected broken-app in ListForStatus(), got %#v", apps)
	}
	if found.CurrentPath != "" || found.Version != "" {
		t.Fatalf("expected empty CurrentPath/Version for failed app, got %#v", found)
	}

	statusSvc := NewStatusService(noopAppContext{})
	res := statusSvc.checkApp(*found, nil)
	if !res.Failed {
		t.Fatal("expected Failed=true for broken-app")
	}
}

func TestStatusFindLatestVersion_PinsAndLocalManifest(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("USERPROFILE", tmpHome)

	bucketRoot := filepath.Join(tmpHome, "scoop", "buckets", "main")
	bucketManifestDir := filepath.Join(bucketRoot, "bucket")
	if err := os.MkdirAll(bucketManifestDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bucketManifestDir, "demo.json"), []byte(`{"version":"2.0.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	buckets := []BucketInfo{{Name: "main", Path: bucketRoot, ManifestDir: bucketManifestDir}}

	userManifestPath := scoop.UserManifestPath("demo")
	if err := os.MkdirAll(filepath.Dir(userManifestPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(userManifestPath, []byte(`{"version":"1.0.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	localManifestPath := filepath.Join(tmpHome, "custom-demo.json")
	if err := os.WriteFile(localManifestPath, []byte(`{"version":"1.5.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	svc := NewStatusService(noopAppContext{})

	t.Run("pinned workspace manifest stays at pinned version", func(t *testing.T) {
		res := svc.checkApp(InstalledApp{
			Name:        "demo",
			Scope:       scoop.ScopeUser,
			CurrentPath: filepath.Join(tmpHome, "scoop", "apps", "demo", "1.0.0"),
			Version:     "1.0.0",
			URL:         userManifestPath,
		}, buckets)
		if res.Latest != "1.0.0" {
			t.Fatalf("Latest = %q, want 1.0.0", res.Latest)
		}
		if res.Outdated {
			t.Fatal("expected pinned app not to be marked outdated")
		}
	})

	t.Run("local manifest path detects newer version in local file", func(t *testing.T) {
		res := svc.checkApp(InstalledApp{
			Name:        "custom-demo",
			Scope:       scoop.ScopeUser,
			CurrentPath: filepath.Join(tmpHome, "scoop", "apps", "custom-demo", "1.0.0"),
			Version:     "1.0.0",
			URL:         localManifestPath,
		}, buckets)
		if res.Latest != "1.5.0" {
			t.Fatalf("Latest = %q, want 1.5.0", res.Latest)
		}
		if !res.Outdated {
			t.Fatal("expected local manifest app to be marked outdated")
		}
	})
}
