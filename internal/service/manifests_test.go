package service

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"go.noz.one/scg/internal/scoop"
)

type noopLogger struct{}

func (noopLogger) Log(string)          {}
func (noopLogger) Info(string)         {}
func (noopLogger) Success(string)      {}
func (noopLogger) Warn(string)         {}
func (noopLogger) Error(string)        {}
func (noopLogger) Verbose(string)      {}
func (noopLogger) Header(string)       {}
func (noopLogger) Detail(string)       {}
func (noopLogger) Done(string, string) {}
func (noopLogger) Skip(string, string) {}
func (noopLogger) Dry(string, string)  {}
func (noopLogger) Newline()            {}

type noopAppContext struct{}

func (noopAppContext) GetLogger() Logger { return noopLogger{} }
func (noopAppContext) GetVerbose() bool  { return false }

func TestBucketRankKnownBeforeUnknown(t *testing.T) {
	mainRank := bucketRank("main")
	extrasRank := bucketRank("extras")
	unknownRank := bucketRank("zzz-custom")

	if mainRank >= unknownRank {
		t.Fatalf("expected known bucket rank to be better than unknown: main=%d unknown=%d", mainRank, unknownRank)
	}
	if extrasRank >= unknownRank {
		t.Fatalf("expected known bucket rank to be better than unknown: extras=%d unknown=%d", extrasRank, unknownRank)
	}
}

func TestFindHistoricalManifestInGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	tmpHome := t.TempDir()
	t.Setenv("USERPROFILE", tmpHome)

	bucketRoot := filepath.Join(tmpHome, "scoop", "buckets", "testbucket")
	bucketDir := filepath.Join(bucketRoot, "bucket")
	if err := os.MkdirAll(bucketDir, 0o755); err != nil {
		t.Fatal(err)
	}

	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = bucketRoot
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}

	runGit("init")
	runGit("config", "user.name", "Test User")
	runGit("config", "user.email", "test@example.com")
	runGit("config", "commit.gpgsign", "false")

	manifestPath := filepath.Join(bucketDir, "demo.json")
	for _, ver := range []string{"1.0.0", "1.2.0", "1.2.3", "2.0.0"} {
		body := `{"version":"` + ver + `","url":"https://example.com/` + ver + `.zip"}` + "\n"
		if err := os.WriteFile(manifestPath, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		runGit("add", "bucket/demo.json")
		runGit("commit", "-m", "demo "+ver)
	}

	headManifest, err := scoop.ReadManifest(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	foundBucket := &FoundManifest{
		Source:   "bucket",
		Scope:    scoop.ScopeUser,
		Bucket:   "testbucket",
		App:      "demo",
		FilePath: manifestPath,
		Manifest: headManifest,
	}

	svc := NewManifestService(noopAppContext{})

	for _, wantVer := range []string{"2.0.0", "1.2.0", "1.0.0"} {
		m, raw, ok := svc.FindHistoricalManifestInGit(foundBucket, wantVer)
		if !ok || m == nil || len(raw) == 0 {
			t.Fatalf("FindHistoricalManifestInGit(%q) = (%v, len=%d, %v), want match", wantVer, m, len(raw), ok)
		}
		if m.Version != wantVer {
			t.Fatalf("FindHistoricalManifestInGit(%q).Version = %q, want exact match", wantVer, m.Version)
		}
	}

	if _, _, ok := svc.FindHistoricalManifestInGit(foundBucket, "9.9.9"); ok {
		t.Fatal("expected missing version 9.9.9 to return false")
	}

	cfgDir := filepath.Join(tmpHome, ".config", "scoop")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.json"), []byte(`{"use_git_history": false}`), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, _, ok := svc.FindHistoricalManifestInGit(foundBucket, "1.0.0"); ok {
		t.Fatal("expected use_git_history=false to disable git history lookup")
	}
}
