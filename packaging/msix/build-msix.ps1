# Build MSIX package for Microsoft Store / Sideloading
# Usage: powershell -ExecutionPolicy Bypass -File packaging\msix\build-msix.ps1 [-Publisher "CN=..."] [-Version "1.2.1.0"]
param(
  [string]$Publisher = "",
  [string]$Version = "1.2.1.0"
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
$stage = Join-Path $root "dist\msix-stage"
$assetsOut = Join-Path $stage "Assets"
$outMsix = Join-Path $root "dist\MultiWANPersonal_$Version`_x64.msix"

Write-Host "==> Building multiwan.exe (Windows GUI, x64)..." -ForegroundColor Cyan
Push-Location $root
try {
  $env:GOOS = "windows"
  $env:GOARCH = "amd64"
  go build -ldflags="-s -w -H windowsgui" -o (Join-Path $root "dist\multiwan.exe") .
  if ($LASTEXITCODE -ne 0) { throw "go build failed" }
} finally {
  Pop-Location
}

if (Test-Path $stage) { Remove-Item -Recurse -Force $stage }
New-Item -ItemType Directory -Force -Path $assetsOut | Out-Null

Copy-Item (Join-Path $root "dist\multiwan.exe") (Join-Path $stage "multiwan.exe")
Copy-Item (Join-Path $PSScriptRoot "Assets\*.png") $assetsOut

$manifest = Get-Content (Join-Path $PSScriptRoot "AppxManifest.xml") -Raw
if ($Publisher -ne "") {
  $manifest = $manifest -creplace '\bPublisher="[^"]+"', ('Publisher="' + $Publisher + '"')
}
$manifest = $manifest -creplace '(?<!Min|Max)\bVersion="[^"]+"', ('Version="' + $Version + '"')
$utf8NoBom = New-Object System.Text.UTF8Encoding($false)
[System.IO.File]::WriteAllText((Join-Path $stage "AppxManifest.xml"), $manifest, $utf8NoBom)

# Locate MakeAppx.exe from Windows 10/11 SDK
$makeAppx = Get-ChildItem "C:\Program Files (x86)\Windows Kits\10\bin\*\x64\MakeAppx.exe" -ErrorAction SilentlyContinue |
  Sort-Object FullName -Descending | Select-Object -First 1

if (-not $makeAppx) {
  Write-Warning "MakeAppx.exe not found (Windows 10/11 SDK not installed)."
  Write-Host "MSIX staging directory is ready at: $stage" -ForegroundColor Yellow
  Write-Host "Install Windows SDK, then run: MakeAppx.exe pack /d `"$stage`" /p `"$outMsix`" /o"
  exit 0
}

Write-Host "==> Packing MSIX with $($makeAppx.FullName)..." -ForegroundColor Cyan
& $makeAppx.FullName pack /d $stage /p $outMsix /o
if ($LASTEXITCODE -ne 0) { throw "MakeAppx pack failed" }

Write-Host "==> MSIX package created: $outMsix" -ForegroundColor Green
