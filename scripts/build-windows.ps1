# TermFlock local build script for Windows PowerShell 5.1 and PowerShell 7+.
#
# Clean, verifiable release build from source, stopping at the first failure.
# Steps (see also docs/release.md):
#   1. Read and validate the VERSION file - the single source of the release
#      number, used for the exe name and injected into the UI by Vite.
#   2. Frontend (Node.js 24, see README):
#        npm.cmd ci, npm.cmd run check, npm.cmd test, npm.cmd run build
#   3. Module root:
#        go test -mod=readonly ./...
#        go vet -mod=readonly ./...
#        go build -tags production -trimpath -ldflags "-H windowsgui -s -w"
#      with the README production flags and the existing Windows icon resource
#      rsrc_windows_amd64.syso, which Go embeds automatically (the file stays
#      in git; regenerate it only as described in README).
#   4. Write bin/TermFlock-<version>.exe and bin/TermFlock-<version>.exe.sha256.
#
# Old exe files in bin\ are never removed. Rebuilding the same version only
# overwrites its own exe and checksum.
#
# Usage, from the module root (the folder that has go.mod and VERSION):
#   powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\build-windows.ps1
#
# This file is ASCII-only on purpose: PowerShell 5.1 reads ASCII the same way
# with or without a BOM, under any system code page.

param([switch]$Portable)

$ErrorActionPreference = 'Stop'
$tags = if ($Portable) { 'production,portable' } else { 'production' }
$mode = if ($Portable) { 'portable' } else { 'production' }
$startedAt = Get-Date

function Assert-Step([string]$Name, [int]$ExitCode) {
    if ($ExitCode -ne 0) {
        throw ('{0} failed with exit code {1}.' -f $Name, $ExitCode)
    }
}

try {
    # --- locate the module ------------------------------------------------------

    $root = Split-Path -Parent $PSScriptRoot
    $frontend = Join-Path $root 'frontend'

    if (-not (Test-Path -LiteralPath (Join-Path $root 'go.mod'))) {
        throw ('go.mod not found in {0}. Keep this script inside the termflock scripts folder.' -f $root)
    }

    # --- VERSION: the single source of the release number ------------------------

    $versionPath = Join-Path $root 'VERSION'
    if (-not (Test-Path -LiteralPath $versionPath)) {
        throw ('VERSION file not found: {0}' -f $versionPath)
    }
    $lines = @(Get-Content -LiteralPath $versionPath)
    $version = @($lines | ForEach-Object { $_.Trim() } | Where-Object { $_ })[0]
    if (-not $version) {
        throw ('VERSION has no version number line: {0}' -f $versionPath)
    }
    if ($version -notmatch '^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$') {
        throw ('VERSION must hold a MAJOR.MINOR.PATCH number such as 0.3.7, got {0}. Use plain text without a BOM.' -f $version)
    }

    # --- required tools -----------------------------------------------------------

    foreach ($tool in @('node', 'npm.cmd', 'go')) {
        if ($null -eq (Get-Command $tool -ErrorAction SilentlyContinue)) {
            throw ('{0} not found in PATH. Install Node.js 24 and Go, then rerun.' -f $tool)
        }
    }
    Write-Host ('TermFlock {0} | node {1} | {2}' -f $version, (node --version), (go version))

    # --- 1. frontend: install, check, test, build ----------------------------------

    Write-Host ''
    Write-Host '==> frontend: npm.cmd ci'
    Push-Location $frontend
    try {
        & npm.cmd ci
        Assert-Step 'npm.cmd ci' $LASTEXITCODE

        Write-Host ''
        Write-Host '==> frontend: npm.cmd run check'
        & npm.cmd run check
        Assert-Step 'npm.cmd run check' $LASTEXITCODE

        Write-Host ''
        Write-Host '==> frontend: npm.cmd test'
        & npm.cmd test
        Assert-Step 'npm.cmd test' $LASTEXITCODE

        Write-Host ''
        Write-Host '==> frontend: npm.cmd run build'
        & npm.cmd run build -- --mode $mode
        Assert-Step 'npm.cmd run build' $LASTEXITCODE
    }
    finally {
        Pop-Location
    }

    # --- 2. Go: tests, vet, production build ----------------------------------------

    $binDir = Join-Path $root 'bin'
    $exeName = 'TermFlock-{0}.exe' -f $version
    if ($Portable) { $exeName = 'TermFlock-{0}-Portable.exe' -f $version }
    $exePath = Join-Path $binDir $exeName
    $sysoPath = Join-Path $root 'rsrc_windows_amd64.syso'

    Push-Location $root
    try {
        Write-Host ''
        Write-Host '==> go test -mod=readonly ./...'
        & go test -mod=readonly -tags $tags ./...
        Assert-Step 'go test' $LASTEXITCODE

        Write-Host ''
        Write-Host '==> go vet -mod=readonly ./...'
        & go vet -mod=readonly -tags $tags ./...
        Assert-Step 'go vet' $LASTEXITCODE

        if (-not (Test-Path -LiteralPath $sysoPath)) {
            throw ('Windows icon resource not found: {0}. It must stay in the repository (see README).' -f $sysoPath)
        }
        if (-not (Test-Path -LiteralPath $binDir)) {
            New-Item -ItemType Directory -Path $binDir | Out-Null
        }
        if (Test-Path -LiteralPath $exePath) {
            Write-Host ''
            Write-Host ('note: {0} already exists; this rebuild overwrites it, other exe files stay.' -f $exeName)
        }

        Write-Host ''
        Write-Host '==> go build -tags production -trimpath -ldflags "-H windowsgui -s -w"'
        & go build -buildvcs=false -mod=readonly -tags $tags -trimpath -ldflags "-H windowsgui -s -w" -o $exePath .
        Assert-Step 'go build' $LASTEXITCODE
    }
    finally {
        Pop-Location
    }

    if (-not (Test-Path -LiteralPath $exePath)) {
        throw ('go build reported success but {0} was not created.' -f $exePath)
    }

    # --- 3. checksum -------------------------------------------------------------------

    $hash = (Get-FileHash -LiteralPath $exePath -Algorithm SHA256).Hash.ToLowerInvariant()
    $shaPath = Join-Path $binDir ('{0}.sha256' -f $exeName)
    Set-Content -LiteralPath $shaPath -Value ('{0}  {1}' -f $hash, $exeName) -Encoding Ascii

    # --- summary --------------------------------------------------------------------------

    Write-Host ''
    Write-Host 'BUILD OK' -ForegroundColor Green
    Write-Host ('exe:     {0}' -f $exePath)
    Write-Host ('sha256:  {0}' -f $hash)
    Write-Host ('sumfile: {0}' -f $shaPath)
    Write-Host ('time:    {0:hh\:mm\:ss}' -f ((Get-Date) - $startedAt))
    exit 0
}
catch {
    Write-Host ''
    Write-Host ('BUILD FAILED: {0}' -f $_.Exception.Message) -ForegroundColor Red
    exit 1
}
