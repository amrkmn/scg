param(
    [string]$Version,
    [ValidateSet('amd64', '386', 'arm64')]
    [string]$Arch,
    [switch]$All
)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot

function Assert-BuildTools {
    $missing = @()
    if (-not (Get-Command 'go' -ErrorAction SilentlyContinue)) {
        $missing += "  - go: install Go 1.26+ from https://go.dev/dl/ and ensure 'go' is on PATH."
    }
    if (-not (Get-Command 'zig' -ErrorAction SilentlyContinue)) {
        $missing += "  - zig: install Zig 0.17.0+ (see https://ziglang.org/download/) and ensure 'zig' is on PATH."
    }
    if (-not (Get-Command 'git' -ErrorAction SilentlyContinue)) {
        $missing += "  - git: install Git from https://git-scm.com/downloads and ensure 'git' is on PATH."
    }
    if ($missing.Count -gt 0) {
        Write-Error ("scg build requires missing tools on PATH:`n" + ($missing -join "`n"))
        exit 1
    }
}

Assert-BuildTools

if (-not $Version) {
    if ($env:VERSION) {
        $Version = $env:VERSION
    } else {
        # Base version = latest reachable git tag (e.g. v0.4.6); fall back to v0.0.0.
        $base = $null
        try {
            $sha = git -C $root rev-parse --short HEAD 2>$null
            $base = git -C $root describe --tags --abbrev=0 --match 'v*' 2>$null
        } catch {
            $sha = 'unknown'
        }
        if (-not $base) {
            $base = 'v0.0.0'
        } elseif ($base -match '-') {
            # Drop any -nightly/-dev suffix (e.g. v0.4.6-nightly.20260901.abc1234 -> v0.4.6).
            $base = ($base -split '-')[0]
        }
        $date = (Get-Date -Format 'yyyyMMdd')
        $time = (Get-Date -Format 'HHmmss')
        $Version = "$base-dev.$date.$time.$sha"
    }
}

function Get-NativeArch {
    $arch = $env:PROCESSOR_ARCHITECTURE
    switch ($arch) {
        'AMD64'  { return 'amd64' }
        'x86'    { return '386' }
        'ARM64'  { return 'arm64' }
        default  { return 'amd64' }
    }
}

function Build-One {
    param(
        [string]$TargetArch,
        [string]$OutputName
    )

    if ($TargetArch -eq 'amd64') {
        $zigTarget = 'x86_64-windows-gnu'
        $zigPrefix = 'zig-out/x64'
        $goos = 'windows'
        $goarch = 'amd64'
    } elseif ($TargetArch -eq '386') {
        $zigTarget = 'x86-windows-gnu'
        $zigPrefix = 'zig-out/x86'
        $goos = 'windows'
        $goarch = '386'
    } else {
        $zigTarget = 'aarch64-windows-gnu'
        $zigPrefix = 'zig-out/arm64'
        $goos = 'windows'
        $goarch = 'arm64'
    }

    # Build shim for target arch
    Push-Location "$root\shim"
    try {
        & zig build "-Dtarget=$zigTarget" --release=small -Dstrip=true --prefix $zigPrefix
        if ($LASTEXITCODE -ne 0) {
            throw "zig build failed for $TargetArch"
        }
    } finally {
        Pop-Location
    }

    $assetsDir = "$root\internal\install\assets"
    if (-not (Test-Path $assetsDir)) {
        New-Item -ItemType Directory -Path $assetsDir -Force | Out-Null
    }
    Copy-Item "$root\shim\$zigPrefix\bin\shim.exe" $assetsDir -Force

    # Build Go binary
    $distDir = "$root\dist"
    if (-not (Test-Path $distDir)) {
        New-Item -ItemType Directory -Path $distDir -Force | Out-Null
    }

    Write-Host "Building scg $Version [$TargetArch] ..."
    $env:CGO_ENABLED = '0'
    $env:GOOS = $goos
    $env:GOARCH = $goarch
    go build -ldflags "-X main.Version=$Version -s -w" -o "$distDir\$OutputName" ./cmd
    if ($LASTEXITCODE -ne 0) {
        throw "go build failed for $TargetArch"
    }
    Write-Host "Done: $distDir\$OutputName"
}

if ($All) {
    Build-One 'amd64' 'scg-amd64.exe'
    Build-One '386'   'scg-386.exe'
    Build-One 'arm64' 'scg-arm64.exe'
    return
}

$targetArch = if ($Arch) { $Arch } else { Get-NativeArch }
$outputName = if ($Arch) { "scg-$Arch.exe" } else { 'scg.exe' }
Build-One $targetArch $outputName
