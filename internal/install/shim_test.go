package install

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseBinField(t *testing.T) {
	tests := []struct {
		name  string
		input any
		want  []ShimDef
	}{
		{
			name:  "nil input",
			input: nil,
			want:  nil,
		},
		{
			name:  "string input",
			input: "bin/app.exe",
			want:  []ShimDef{{Target: "bin/app.exe", Name: "app"}},
		},
		{
			name:  "string with path",
			input: "bin/git/cmd/git.exe",
			want:  []ShimDef{{Target: "bin/git/cmd/git.exe", Name: "git"}},
		},
		{
			name:  "array of strings",
			input: []any{"bin/app.exe", "bin/helper.exe"},
			want: []ShimDef{
				{Target: "bin/app.exe", Name: "app"},
				{Target: "bin/helper.exe", Name: "helper"},
			},
		},
		{
			name:  "array with alias",
			input: []any{[]any{"bin/app.exe", "myapp"}},
			want: []ShimDef{
				{Target: "bin/app.exe", Name: "myapp"},
			},
		},
		{
			name:  "array with alias and args",
			input: []any{[]any{"bin/app.exe", "myapp", "--flag"}},
			want: []ShimDef{
				{Target: "bin/app.exe", Name: "myapp", Args: "--flag"},
			},
		},
		{
			name:  "map input",
			input: map[string]any{"bin/app.exe": "myapp"},
			want: []ShimDef{
				{Target: "bin/app.exe", Name: "myapp"},
			},
		},
		{
			name:  "map with empty alias uses basename",
			input: map[string]any{"bin/app.exe": ""},
			want: []ShimDef{
				{Target: "bin/app.exe", Name: "app"},
			},
		},
		{
			name: "mixed array",
			input: []any{
				"cmd/git.exe",
				[]any{"cmd/git-gui.exe", "git-gui", "--gui"},
			},
			want: []ShimDef{
				{Target: "cmd/git.exe", Name: "git"},
				{Target: "cmd/git-gui.exe", Name: "git-gui", Args: "--gui"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ParseBinField(tt.input, "64bit")
			if len(got) != len(tt.want) {
				t.Fatalf("ParseBinField() = %d results, want %d", len(got), len(tt.want))
			}
			for i, g := range got {
				w := tt.want[i]
				if g.Target != w.Target {
					t.Errorf("result[%d].Target = %q, want %q", i, g.Target, w.Target)
				}
				if g.Name != w.Name {
					t.Errorf("result[%d].Name = %q, want %q", i, g.Name, w.Name)
				}
				if g.Args != w.Args {
					t.Errorf("result[%d].Args = %q, want %q", i, g.Args, w.Args)
				}
			}
		})
	}
}

func TestParseArchBinField(t *testing.T) {
	archData := map[string]any{
		"64bit": map[string]any{
			"bin": "bin/app64.exe",
		},
		"32bit": map[string]any{
			"bin": "bin/app32.exe",
		},
	}

	t.Run("64bit arch", func(t *testing.T) {
		got := ParseArchBinField(archData, "64bit")
		if len(got) != 1 {
			t.Fatalf("ParseArchBinField 64bit = %d results, want 1", len(got))
		}
		if got[0].Target != "bin/app64.exe" {
			t.Errorf("ParseArchBinField 64bit target = %q, want %q", got[0].Target, "bin/app64.exe")
		}
	})

	t.Run("32bit arch", func(t *testing.T) {
		got := ParseArchBinField(archData, "32bit")
		if len(got) != 1 {
			t.Fatalf("ParseArchBinField 32bit = %d results, want 1", len(got))
		}
		if got[0].Target != "bin/app32.exe" {
			t.Errorf("ParseArchBinField 32bit target = %q, want %q", got[0].Target, "bin/app32.exe")
		}
	})

	t.Run("missing arch", func(t *testing.T) {
		got := ParseArchBinField(archData, "arm64")
		if got != nil {
			t.Errorf("ParseArchBinField arm64 = %v, want nil", got)
		}
	})

	t.Run("nil data", func(t *testing.T) {
		got := ParseArchBinField(nil, "64bit")
		if got != nil {
			t.Errorf("ParseArchBinField nil = %v, want nil", got)
		}
	})
}

func TestParseBinFieldBasename(t *testing.T) {
	got := ParseBinField("deep/nested/path/myapp.exe", "64bit")
	if len(got) != 1 {
		t.Fatal("expected 1 result")
	}
	if got[0].Name != "myapp" {
		t.Errorf("Name = %q, want %q", got[0].Name, "myapp")
	}
}

func TestParseBinFieldEmptyArray(t *testing.T) {
	got := ParseBinField([]any{}, "64bit")
	if got != nil {
		t.Errorf("ParseBinField empty array = %v, want nil", got)
	}
}

func TestParseBinFieldSingleItemArray(t *testing.T) {
	got := ParseBinField([]any{"app.exe"}, "64bit")
	if len(got) != 1 {
		t.Fatalf("expected 1 result, got %d", len(got))
	}
	if got[0].Target != "app.exe" {
		t.Errorf("Target = %q, want %q", got[0].Target, "app.exe")
	}
}

func TestShimName(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"wush.exe", "wush"},
		{"terraform.cmd", "terraform"},
		{"script.ps1", "script"},
		{"tool.bat", "tool"},
		{"bin/app.exe", "app"},
		{"noext", "noext"},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			if got := shimName(tt.input); got != tt.want {
				t.Errorf("shimName(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func writeSyntheticPE(t *testing.T, path string, magic, subsystem uint16) {
	t.Helper()
	writeSyntheticPEWithMachine(t, path, 0x8664, magic, subsystem)
}

func writeSyntheticPEWithMachine(t *testing.T, path string, machine, magic, subsystem uint16) {
	t.Helper()
	const eLfanew uint32 = 0x80
	buf := make([]byte, eLfanew+peSubsystemOffset+2)
	binary.LittleEndian.PutUint16(buf[0:2], peDOSSignature)
	binary.LittleEndian.PutUint32(buf[peLfanewOffset:peLfanewOffset+4], eLfanew)
	binary.LittleEndian.PutUint32(buf[eLfanew:eLfanew+4], peNTSignature)
	binary.LittleEndian.PutUint16(buf[eLfanew+peMachineOffset:eLfanew+peMachineOffset+2], machine)
	binary.LittleEndian.PutUint16(buf[eLfanew+peOptHeaderOffset:eLfanew+peOptHeaderOffset+2], magic)
	binary.LittleEndian.PutUint16(buf[eLfanew+peSubsystemOffset:eLfanew+peSubsystemOffset+2], subsystem)
	if err := os.WriteFile(path, buf, 0o755); err != nil {
		t.Fatalf("failed to write synthetic PE: %v", err)
	}
}

func TestPESubsystem(t *testing.T) {
	t.Run("valid PE32 and PE32+ roundtrip", func(t *testing.T) {
		tests := []struct {
			name    string
			magic   uint16
			initial uint16
			patched uint16
		}{
			{"PE32 CUI to GUI", peOptionalMagic32, imageSubsystemWindowsCUI, imageSubsystemWindowsGUI},
			{"PE32+ GUI to CUI", peOptionalMagic64, imageSubsystemWindowsGUI, imageSubsystemWindowsCUI},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				p := filepath.Join(t.TempDir(), "app.exe")
				writeSyntheticPE(t, p, tt.magic, tt.initial)

				got, ok := getPESubsystem(p)
				if !ok || got != tt.initial {
					t.Fatalf("getPESubsystem() = (%d, %v), want (%d, true)", got, ok, tt.initial)
				}

				if err := setPESubsystem(p, tt.patched); err != nil {
					t.Fatalf("setPESubsystem(%d) unexpected error: %v", tt.patched, err)
				}

				got, ok = getPESubsystem(p)
				if !ok || got != tt.patched {
					t.Fatalf("after patch getPESubsystem() = (%d, %v), want (%d, true)", got, ok, tt.patched)
				}
			})
		}
	})

	t.Run("invalid and missing files", func(t *testing.T) {
		dir := t.TempDir()

		nonPE := filepath.Join(dir, "text.txt")
		if err := os.WriteFile(nonPE, []byte("not a PE executable"), 0o644); err != nil {
			t.Fatal(err)
		}

		truncated := filepath.Join(dir, "truncated.exe")
		truncBuf := make([]byte, peDOSHeaderMinSize)
		binary.LittleEndian.PutUint16(truncBuf[0:2], peDOSSignature)
		binary.LittleEndian.PutUint32(truncBuf[peLfanewOffset:peLfanewOffset+4], 0x80)
		if err := os.WriteFile(truncated, truncBuf, 0o644); err != nil {
			t.Fatal(err)
		}

		badLfanew := filepath.Join(dir, "bad_lfanew.exe")
		badLfaBuf := make([]byte, 0x100)
		binary.LittleEndian.PutUint16(badLfaBuf[0:2], peDOSSignature)
		binary.LittleEndian.PutUint32(badLfaBuf[peLfanewOffset:peLfanewOffset+4], 0x10)
		if err := os.WriteFile(badLfanew, badLfaBuf, 0o644); err != nil {
			t.Fatal(err)
		}

		badNT := filepath.Join(dir, "bad_nt.exe")
		writeSyntheticPE(t, badNT, peOptionalMagic64, imageSubsystemWindowsCUI)
		raw, err := os.ReadFile(badNT)
		if err != nil {
			t.Fatal(err)
		}
		binary.LittleEndian.PutUint32(raw[0x80:0x84], 0x00004142)
		if err := os.WriteFile(badNT, raw, 0o644); err != nil {
			t.Fatal(err)
		}

		badMagic := filepath.Join(dir, "bad_magic.exe")
		writeSyntheticPE(t, badMagic, 0x0999, imageSubsystemWindowsCUI)

		missing := filepath.Join(dir, "missing.exe")

		for _, p := range []string{nonPE, truncated, badLfanew, badNT, badMagic, missing} {
			if sub, ok := getPESubsystem(p); ok {
				t.Errorf("getPESubsystem(%s) = (%d, true), want (_, false)", filepath.Base(p), sub)
			}
			if err := setPESubsystem(p, imageSubsystemWindowsGUI); err == nil {
				t.Errorf("setPESubsystem(%s) = nil, want error", filepath.Base(p))
			}
		}
	})
}

func TestCreateSingleShimSubsystem(t *testing.T) {
	tests := []struct {
		name          string
		setupTarget   func(t *testing.T, targetPath string)
		wantSubsystem uint16
	}{
		{
			name: "GUI target patches shim exe subsystem to GUI",
			setupTarget: func(t *testing.T, targetPath string) {
				writeSyntheticPE(t, targetPath, peOptionalMagic64, imageSubsystemWindowsGUI)
			},
			wantSubsystem: imageSubsystemWindowsGUI,
		},
		{
			name: "CUI target keeps shim exe subsystem as CUI",
			setupTarget: func(t *testing.T, targetPath string) {
				writeSyntheticPE(t, targetPath, peOptionalMagic64, imageSubsystemWindowsCUI)
			},
			wantSubsystem: imageSubsystemWindowsCUI,
		},
		{
			name: "non-PE target keeps shim exe subsystem as CUI",
			setupTarget: func(t *testing.T, targetPath string) {
				if err := os.WriteFile(targetPath, []byte("script"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			wantSubsystem: imageSubsystemWindowsCUI,
		},
		{
			name:          "missing target keeps shim exe subsystem as CUI",
			setupTarget:   func(t *testing.T, targetPath string) {},
			wantSubsystem: imageSubsystemWindowsCUI,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			appDir := filepath.Join(root, "app")
			shimDir := filepath.Join(root, "shims")
			if err := os.MkdirAll(appDir, 0o755); err != nil {
				t.Fatal(err)
			}

			targetPath := filepath.Join(appDir, "tool.exe")
			tt.setupTarget(t, targetPath)

			def := ShimDef{Target: "tool.exe", Name: "tool"}
			if err := createSingleShim(def, appDir, shimDir); err != nil {
				t.Fatalf("createSingleShim() unexpected error: %v", err)
			}

			shimFile, err := os.ReadFile(filepath.Join(shimDir, "tool.shim"))
			if err != nil {
				t.Fatalf("failed to read .shim file: %v", err)
			}
			if !strings.Contains(string(shimFile), targetPath) {
				t.Errorf(".shim content %q missing target path %q", string(shimFile), targetPath)
			}

			gotSub, ok := getPESubsystem(filepath.Join(shimDir, "tool.exe"))
			if !ok {
				t.Fatal("getPESubsystem(shim.exe) returned false")
			}
			if gotSub != tt.wantSubsystem {
				t.Errorf("shim subsystem = %d, want %d", gotSub, tt.wantSubsystem)
			}
		})
	}
}

func TestPEMachineAndWoW64PathRewrite(t *testing.T) {
	dir := t.TempDir()
	x86Exe := filepath.Join(dir, "x86.exe")
	x64Exe := filepath.Join(dir, "x64.exe")
	writeSyntheticPEWithMachine(t, x86Exe, imageFileMachineI386, peOptionalMagic32, imageSubsystemWindowsCUI)
	writeSyntheticPEWithMachine(t, x64Exe, 0x8664, peOptionalMagic64, imageSubsystemWindowsCUI)

	if m, ok := getPEMachine(x86Exe); !ok || m != imageFileMachineI386 {
		t.Fatalf("getPEMachine(x86) = (%#x, %v), want (%#x, true)", m, ok, imageFileMachineI386)
	}
	if m, ok := getPEMachine(x64Exe); !ok || m != 0x8664 {
		t.Fatalf("getPEMachine(x64) = (%#x, %v), want (0x8664, true)", m, ok)
	}

	tests := []struct {
		name    string
		target  string
		machine uint16
		is64    bool
		want    string
	}{
		{"x86 shim rewrites System32 to Sysnative", `C:\Windows\System32\curl.exe`, imageFileMachineI386, true, `C:\Windows\Sysnative\curl.exe`},
		{"x86 shim rewrites SysWOW64 case-insensitively", `c:\windows\syswow64\app.exe`, imageFileMachineI386, true, `C:\Windows\System32\app.exe`},
		{"x86 shim ignores non-exact System32 prefix", `C:\Windows\System32Extra\app.exe`, imageFileMachineI386, true, `C:\Windows\System32Extra\app.exe`},
		{"64-bit shim does not rewrite", `C:\Windows\System32\curl.exe`, 0x8664, true, `C:\Windows\System32\curl.exe`},
		{"32-bit OS does not rewrite", `C:\Windows\System32\curl.exe`, imageFileMachineI386, false, `C:\Windows\System32\curl.exe`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := rewriteWoW64SystemPath(tt.target, tt.machine, tt.is64, `C:\Windows`); got != tt.want {
				t.Errorf("rewriteWoW64SystemPath(%q) = %q, want %q", tt.target, got, tt.want)
			}
		})
	}
}

func TestResolveShimTargetPath_SysnativeFallback(t *testing.T) {
	winRoot := t.TempDir()
	sys32Exe := filepath.Join(winRoot, "System32", "curl.exe")
	if err := os.MkdirAll(filepath.Dir(sys32Exe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sys32Exe, []byte("exe"), 0o644); err != nil {
		t.Fatal(err)
	}

	sysnativePath := filepath.Join(winRoot, "Sysnative", "curl.exe")
	resolved, ok := ResolveShimTargetPath(sysnativePath)
	if !ok || resolved != sys32Exe {
		t.Fatalf("ResolveShimTargetPath(%q) = (%q, %v), want (%q, true)", sysnativePath, resolved, ok, sys32Exe)
	}

	if _, ok := ResolveShimTargetPath(filepath.Join(winRoot, "Sysnative", "missing.exe")); ok {
		t.Fatal("expected missing target to return false")
	}
}
