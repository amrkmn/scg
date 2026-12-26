package install

import (
	"archive/zip"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIsSevenZipArchive(t *testing.T) {
	tests := []struct {
		ext  string
		want bool
	}{
		{".7z", true},
		{".tar", true},
		{".gz", true},
		{".bz2", true},
		{".xz", true},
		{".tgz", true},
		{".lzma", true},
		{".lz4", true},
		{".zst", true},
		{".zip", false},
		{".msi", false},
		{".txt", false},
		{".exe", true},
		{".tar.gz", true},
		{".tar.bz2", true},
		{".tar.xz", true},
	}

	for _, tt := range tests {
		t.Run(tt.ext, func(t *testing.T) {
			got := isSevenZipArchive(tt.ext)
			if got != tt.want {
				t.Errorf("isSevenZipArchive(%q) = %v, want %v", tt.ext, got, tt.want)
			}
		})
	}
}

func TestShellQuote(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{`C:\test`, `C:\test`},
		{`C:\Program Files\test`, `"C:\Program Files\test"`},
		{`C:\Users\test`, `C:\Users\test`},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := shellQuote(tt.input)
			if got != tt.want {
				t.Errorf("shellQuote(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestContainsSpace(t *testing.T) {
	tests := []struct {
		input string
		want  bool
	}{
		{"nospaces", false},
		{"has space", true},
		{"", false},
		{"  ", true},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := containsSpace(tt.input)
			if got != tt.want {
				t.Errorf("containsSpace(%q) = %v, want %v", tt.input, got, tt.want)
			}
		})
	}
}

func TestExtractExtensionTarVariants(t *testing.T) {
	ext := strings.ToLower(".tar.zst")
	if !isSevenZipArchive(ext) {
		t.Errorf("isSevenZipArchive(%q) = false, want true (compound tar extension)", ext)
	}
}

func TestLooksLikeTar(t *testing.T) {
	tmp := t.TempDir()

	tarLike := filepath.Join(tmp, "payload")
	buf := make([]byte, 262)
	copy(buf[257:262], []byte("ustar"))
	if err := os.WriteFile(tarLike, buf, 0o644); err != nil {
		t.Fatalf("write tar-like file: %v", err)
	}

	isTar, err := looksLikeTar(tarLike)
	if err != nil {
		t.Fatalf("looksLikeTar(tarLike) error: %v", err)
	}
	if !isTar {
		t.Fatalf("looksLikeTar(tarLike) = false, want true")
	}

	notTar := filepath.Join(tmp, "plain.bin")
	if err := os.WriteFile(notTar, []byte("hello"), 0o644); err != nil {
		t.Fatalf("write non-tar file: %v", err)
	}
	isTar, err = looksLikeTar(notTar)
	if err != nil {
		t.Fatalf("looksLikeTar(notTar) error: %v", err)
	}
	if isTar {
		t.Fatalf("looksLikeTar(notTar) = true, want false")
	}
}

func TestIsPathInDir(t *testing.T) {
	base := t.TempDir()
	tests := []struct {
		name   string
		dir    string
		target string
		want   bool
	}{
		{"equal dir", base, base, true},
		{"direct child", base, filepath.Join(base, "bin", "app.exe"), true},
		{"case-insensitive child", base, strings.ToUpper(filepath.Join(base, "sub")), true},
		{"sibling prefix", filepath.Join(base, "app"), filepath.Join(base, "app-other", "file.txt"), false},
		{"parent traversal", base, filepath.Join(base, "..", "escape"), false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsPathInDir(tt.dir, tt.target); got != tt.want {
				t.Errorf("IsPathInDir(%q, %q) = %v, want %v", tt.dir, tt.target, got, tt.want)
			}
		})
	}
}

func TestFlattenExtractDirRejectsEscape(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "dest")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	err := FlattenExtractDir(dest, `..\outside`)
	if err == nil || !strings.Contains(err.Error(), "escapes") {
		t.Fatalf("expected escape error, got: %v", err)
	}
}

func writeTestZip(t *testing.T, zipPath string, entries map[string]string) {
	t.Helper()
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, body := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestExtractZip_RejectsZipSlipWithoutFallback(t *testing.T) {
	tmp := t.TempDir()
	zipPath := filepath.Join(tmp, "evil.zip")
	destDir := filepath.Join(tmp, "dest")
	writeTestZip(t, zipPath, map[string]string{
		"../escaped.txt": "pwned",
	})

	ext := NewExtractor(false, false)
	err := ext.extractZip(zipPath, destDir)
	if !errors.Is(err, errZipSlip) {
		t.Fatalf("expected errZipSlip, got: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(tmp, "escaped.txt")); !os.IsNotExist(statErr) {
		t.Fatal("escaped.txt should not have been created outside destDir")
	}
}

func TestExtractZip_AllowsDoubleDotInFilename(t *testing.T) {
	tmp := t.TempDir()
	zipPath := filepath.Join(tmp, "good.zip")
	destDir := filepath.Join(tmp, "dest")
	writeTestZip(t, zipPath, map[string]string{
		"sub/foo..bar.txt": "hello",
	})

	ext := NewExtractor(false, false)
	if err := ext.extractZip(zipPath, destDir); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(destDir, "sub", "foo..bar.txt"))
	if err != nil {
		t.Fatalf("expected extracted file: %v", err)
	}
	if string(got) != "hello" {
		t.Fatalf("got %q, want %q", string(got), "hello")
	}
}
