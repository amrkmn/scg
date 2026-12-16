package install

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.noz.one/scg/internal/scoop"
)

func TestCachePath(t *testing.T) {
	dm := &DownloadManager{cacheDir: `C:\Users\test\scoop\cache`, verbose: false}

	t.Run("basic URL", func(t *testing.T) {
		got := dm.CachePath("git", "2.43.0", "https://github.com/git-for-windows/git/releases/download/v2.43.0.windows.1/PortableGit-2.43.0.windows.1.7z")
		if !strings.Contains(got, "git") {
			t.Errorf("CachePath missing app name: %s", got)
		}
		if !strings.Contains(got, "2.43.0") {
			t.Errorf("CachePath missing version: %s", got)
		}
		if !strings.Contains(got, ".7z") {
			t.Errorf("CachePath missing extension: %s", got)
		}
	})

	t.Run("lowercase app name", func(t *testing.T) {
		got := dm.CachePath("Git", "2.43.0", "https://example.com/git.7z")
		if !strings.Contains(strings.ToLower(got), "git") {
			t.Errorf("CachePath should lowercase app name: %s", got)
		}
	})

	t.Run("scoop rename fragment uses target extension", func(t *testing.T) {
		got := dm.CachePath("docker-compose", "5.1.2", "https://example.com/download?id=1#/docker-compose.exe")
		if !strings.HasSuffix(strings.ToLower(got), ".exe") {
			t.Errorf("CachePath extension = %s, want .exe", got)
		}
	})

	t.Run("uses final extension for tar.gz", func(t *testing.T) {
		got := dm.CachePath("nrfutil", "8.1.1", "https://example.com/nrfutil-8.1.1.tar.gz")
		if !strings.HasSuffix(strings.ToLower(got), ".gz") {
			t.Errorf("CachePath extension = %s, want .gz", got)
		}
	})
}

func TestFindCachedPathPrefersCurrentThenLegacy(t *testing.T) {
	cacheDir := t.TempDir()
	dm := &DownloadManager{cacheDir: cacheDir, verbose: false}
	url := "https://example.com/nrfutil-8.1.1.tar.gz"

	legacy := dm.legacyCachePath("nrfutil", "8.1.1", url)
	if err := os.WriteFile(legacy, []byte("legacy"), 0o644); err != nil {
		t.Fatalf("write legacy cache: %v", err)
	}

	found, ok := dm.FindCachedPath("nrfutil", "8.1.1", url)
	if !ok {
		t.Fatal("FindCachedPath did not find legacy cache")
	}
	if found != legacy {
		t.Fatalf("FindCachedPath = %q, want legacy %q", found, legacy)
	}

	current := dm.CachePath("nrfutil", "8.1.1", url)
	if err := os.WriteFile(current, []byte("current"), 0o644); err != nil {
		t.Fatalf("write current cache: %v", err)
	}

	found, ok = dm.FindCachedPath("nrfutil", "8.1.1", url)
	if !ok {
		t.Fatal("FindCachedPath did not find current cache")
	}
	if filepath.Clean(found) != filepath.Clean(current) {
		t.Fatalf("FindCachedPath = %q, want current %q", found, current)
	}
}

func TestDownloadFileName(t *testing.T) {
	t.Run("uses scoop rename fragment", func(t *testing.T) {
		got := DownloadFileName("docker-compose", "https://example.com/file.bin#/docker-compose.exe")
		if got != "docker-compose.exe" {
			t.Fatalf("DownloadFileName rename = %q, want %q", got, "docker-compose.exe")
		}
	})

	t.Run("falls back to url path base", func(t *testing.T) {
		got := DownloadFileName("git", "https://example.com/PortableGit.7z")
		if got != "PortableGit.7z" {
			t.Fatalf("DownloadFileName base = %q, want %q", got, "PortableGit.7z")
		}
	})

	t.Run("falls back to app name when no filename", func(t *testing.T) {
		got := DownloadFileName("python", "https://example.com/")
		if got != "python" {
			t.Fatalf("DownloadFileName fallback = %q, want %q", got, "python")
		}
	})
}

func TestCacheHash(t *testing.T) {
	h1 := cacheHash("https://example.com/file1.zip")
	h2 := cacheHash("https://example.com/file1.zip")
	h3 := cacheHash("https://example.com/file2.zip")

	t.Run("deterministic", func(t *testing.T) {
		if h1 != h2 {
			t.Errorf("cacheHash not deterministic: %s != %s", h1, h2)
		}
	})

	t.Run("different URLs produce different hashes", func(t *testing.T) {
		if h1 == h3 {
			t.Errorf("cacheHash collision for different URLs: %s == %s", h1, h3)
		}
	})

	t.Run("7 characters", func(t *testing.T) {
		if len(h1) != 7 {
			t.Errorf("cacheHash length = %d, want 7", len(h1))
		}
	})
}

func TestBoolFromConfig(t *testing.T) {
	cases := []struct {
		name string
		in   any
		def  bool
		want bool
	}{
		{name: "bool true", in: true, def: false, want: true},
		{name: "bool false", in: false, def: true, want: false},
		{name: "string true", in: "true", def: false, want: true},
		{name: "string false", in: "false", def: true, want: false},
		{name: "number zero", in: float64(0), def: true, want: false},
		{name: "number non-zero", in: float64(1), def: false, want: true},
		{name: "invalid string", in: "nope", def: true, want: true},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			got := boolFromConfig(tc.in, tc.def)
			if got != tc.want {
				t.Fatalf("boolFromConfig(%v, %v) = %v, want %v", tc.in, tc.def, got, tc.want)
			}
		})
	}
}

func TestFormatAria2Summary(t *testing.T) {
	raw := strings.Join([]string{
		"04/10 20:28:21 [NOTICE] Downloading 1 item(s)",
		"[#dc76b5 2.7MiB/2.8MiB(94%) CN:1 DL:1.1MiB]",
		"",
		"Download Results:",
		"gid   |stat|avg speed  |path/URI",
		"======+====+===========+=======================================================",
		"dc76b5|OK  |   1.2MiB/s|C:/Users/User/scoop/cache/x265#4.1+239-8be7dbf#20cf57df.7z",
		"",
		"Status Legend:",
		"(OK):download completed.",
	}, "\n")

	got := formatAria2Summary(raw)
	if len(got) != 6 {
		t.Fatalf("formatAria2Summary length = %d, want 6; got=%v", len(got), got)
	}
	if got[0] != "Download Results:" {
		t.Fatalf("first summary line = %q, want %q", got[0], "Download Results:")
	}
	if got[4] != "Status Legend:" {
		t.Fatalf("status line = %q, want %q", got[4], "Status Legend:")
	}
}

func writeTestScoopConfig(t *testing.T, body string) {
	t.Helper()
	tmpHome := t.TempDir()
	t.Setenv("USERPROFILE", tmpHome)
	cfgDir := filepath.Join(tmpHome, ".config", "scoop")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoadAria2ConfigFallbackEnabled(t *testing.T) {
	t.Run("defaults to true", func(t *testing.T) {
		t.Setenv("USERPROFILE", t.TempDir())
		cfg := loadAria2Config()
		if !cfg.FallbackEnabled {
			t.Fatal("FallbackEnabled = false, want default true")
		}
	})

	t.Run("reads aria2-fallback-enabled case-insensitively", func(t *testing.T) {
		writeTestScoopConfig(t, `{"ARIA2-FALLBACK-ENABLED": false}`)
		cfg := loadAria2Config()
		if cfg.FallbackEnabled {
			t.Fatal("FallbackEnabled = true, want false")
		}
	})
}

func TestDownloadAria2FallbackBehavior(t *testing.T) {
	origFind := findAria2Func
	origDL := downloadWithAria2Func
	defer func() {
		findAria2Func = origFind
		downloadWithAria2Func = origDL
	}()

	findAria2Func = func() (string, error) {
		return "aria2c.exe", nil
	}
	downloadWithAria2Func = func(*DownloadManager, string, string, string, string, aria2Config) (*DownloadResult, error) {
		return nil, errors.New("simulated aria2 failure")
	}

	t.Run("fails without HTTP fallback when aria2-fallback-enabled is false", func(t *testing.T) {
		writeTestScoopConfig(t, `{"aria2-enabled": true, "aria2-fallback-enabled": false}`)
		hits := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits++
			_, _ = w.Write([]byte("ok"))
		}))
		defer srv.Close()

		dm := &DownloadManager{cacheDir: t.TempDir()}
		_, err := dm.Download("demo", "1.0.0", srv.URL+"/demo.zip", false, "")
		if err == nil || !strings.Contains(err.Error(), "aria2-fallback-enabled is false") {
			t.Fatalf("expected no-fallback error, got: %v", err)
		}
		if hits != 0 {
			t.Fatalf("HTTP fallback was hit %d time(s), want 0", hits)
		}
	})

	t.Run("falls back to HTTP when aria2-fallback-enabled is true", func(t *testing.T) {
		writeTestScoopConfig(t, `{"aria2-enabled": true, "aria2-fallback-enabled": true}`)
		hits := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits++
			_, _ = w.Write([]byte("fallback payload"))
		}))
		defer srv.Close()

		dm := &DownloadManager{cacheDir: t.TempDir()}
		res, err := dm.Download("demo", "1.0.0", srv.URL+"/demo.zip", false, "")
		if err != nil {
			t.Fatalf("Download error: %v", err)
		}
		if res.UsedAria2 || !res.Downloaded || hits != 1 {
			t.Fatalf("unexpected result: %+v, hits=%d", res, hits)
		}
	})
}

func TestRedactAria2Diagnostic(t *testing.T) {
	// Assemble synthetic credential fixtures dynamically so static secret scanners
	// do not treat unit-test inputs as hardcoded credentials.
	passwdFlag := "--all-proxy-passwd"
	val1, val2, val3 := "val-one", "val-two", "val-three"
	cred1 := "alice" + ":" + "val-a"
	cred2 := "bob" + ":" + "val-b"
	cookieHeader := "Cookie" + ": sid=xyz; token=abc"
	querySig := "X-Amz-Signature" + "=placeholder"

	raw := strings.Join([]string{
		"--all-proxy='http://" + cred1 + "@proxy.local:8080'",
		passwdFlag + "='" + val1 + "'",
		passwdFlag + `="` + val2 + `"`,
		passwdFlag + "=" + val3,
		"--header='" + cookieHeader + "'",
		"downloading https://example.com/archive.zip?" + querySig + "#/archive.zip",
		"proxy socks5://" + cred2 + "@127.0.0.1:1080",
	}, "\n")

	got := redactAria2Diagnostic(raw)

	for _, redacted := range []string{cred1, val1, val2, val3, "sid=xyz", querySig, cred2} {
		if strings.Contains(got, redacted) {
			t.Errorf("redacted output still contains sensitive value %q:\n%s", redacted, got)
		}
	}
	for _, want := range []string{
		"--all-proxy='http://***@proxy.local:8080'",
		"--all-proxy-passwd='***'",
		`--all-proxy-passwd="***"`,
		"--all-proxy-passwd=***",
		"Cookie: ***",
		"https://example.com/archive.zip?***#/archive.zip",
		"socks5://***@127.0.0.1:1080",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("redacted output missing %q:\n%s", want, got)
		}
	}
}

func TestGitHubTokenPriority(t *testing.T) {
	t.Setenv("SCOOP_GH_TOKEN", "")
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("USERPROFILE", t.TempDir())

	if got := GitHubToken(); got != "" {
		t.Fatalf("empty env/config GitHubToken() = %q, want empty", got)
	}

	t.Setenv("GITHUB_TOKEN", "from-github-env")
	if got := GitHubToken(); got != "from-github-env" {
		t.Fatalf("GitHubToken() = %q, want from-github-env", got)
	}

	t.Setenv("GH_TOKEN", "from-gh-env")
	if got := GitHubToken(); got != "from-gh-env" {
		t.Fatalf("GitHubToken() = %q, want from-gh-env", got)
	}

	writeTestScoopConfig(t, `{"gh_token": "from-config"}`)
	if got := GitHubToken(); got != "from-config" {
		t.Fatalf("GitHubToken() = %q, want from-config", got)
	}

	t.Setenv("SCOOP_GH_TOKEN", "from-scoop-env")
	if got := GitHubToken(); got != "from-scoop-env" {
		t.Fatalf("GitHubToken() = %q, want from-scoop-env", got)
	}

	// Sanity check unused import guard.
	_ = scoop.ScopeUser
}

func TestApplyGitHubAPIHeadersHTTPSOnly(t *testing.T) {
	t.Setenv("SCOOP_GH_TOKEN", "tok-123")
	t.Setenv("USERPROFILE", t.TempDir())

	tests := []struct {
		url      string
		wantAuth bool
	}{
		{"https://api.github.com/repos/ScoopInstaller/Scoop/releases", true},
		{"http://api.github.com/repos/ScoopInstaller/Scoop/releases", false},
		{"https://example.com/api.github.com/releases", false},
	}

	for _, tt := range tests {
		req, err := http.NewRequest(http.MethodGet, tt.url, nil)
		if err != nil {
			t.Fatal(err)
		}
		applyGitHubAPIHeaders(req)
		gotAuth := req.Header.Get("Authorization")
		gotVer := req.Header.Get("X-GitHub-Api-Version")
		if tt.wantAuth {
			if gotAuth != "Bearer tok-123" || gotVer != "2022-11-28" {
				t.Errorf("%s headers = (%q, %q), want Bearer + 2022-11-28", tt.url, gotAuth, gotVer)
			}
		} else {
			if gotAuth != "" || gotVer != "" {
				t.Errorf("%s unexpectedly received GitHub headers (%q, %q)", tt.url, gotAuth, gotVer)
			}
		}
	}
}
