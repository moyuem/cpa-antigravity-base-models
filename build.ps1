# Build the plugin as a Windows DLL.
# Requirements: Go 1.24+ and a MinGW-w64 gcc on PATH (cgo is required for -buildmode=c-shared),
# e.g. from MSYS2 (pacman -S mingw-w64-ucrt-x86_64-gcc) or WinLibs.
# Usage: .\build.ps1 [-OutDir <CPA plugins dir>]
param(
    [string]$OutDir = "dist"
)
$ErrorActionPreference = "Stop"
Set-Location $PSScriptRoot

$target = Join-Path $OutDir "windows\amd64"
New-Item -ItemType Directory -Force -Path $target | Out-Null

$env:CGO_ENABLED = "1"
$env:GOOS = "windows"
$env:GOARCH = "amd64"
$env:GOAMD64 = "v1"

go test ./...
if ($LASTEXITCODE -ne 0) { throw "go test failed" }

$dll = Join-Path $target "antigravity-base-models.dll"
go build -trimpath -ldflags="-s -w" -buildmode=c-shared -o $dll .
if ($LASTEXITCODE -ne 0) { throw "go build failed" }
Remove-Item -ErrorAction SilentlyContinue (Join-Path $target "antigravity-base-models.h")
Write-Host "Built $dll"
