# Builds the release files into .\release:
#   hearth-server.exe             the whole server in one file (web app + LiveKit inside)
#   Hearth-Setup-<version>.exe    desktop app installer (installs per user, no admin needed)
#   Hearth-Portable-<version>.exe desktop app, runs without installing
#
# Needs Go, Node.js, and tools\livekit\livekit-server.exe.
#   .\build.ps1            everything
#   .\build.ps1 -Server    only hearth-server.exe
#   .\build.ps1 -Desktop   only the desktop app
#
# Set UPDATE_REPO to owner/name to make desktop apps that update themselves from
# that (public) GitHub repo's releases; latest.yml must be in the release too.
# The server then looks there for newer versions as well, and tells its admins.
param([switch]$Server, [switch]$Desktop)
$ErrorActionPreference = 'Stop'
$root = $PSScriptRoot
$release = Join-Path $root 'release'
if (-not $Server -and -not $Desktop) { $Server = $true; $Desktop = $true }
New-Item -ItemType Directory -Force $release | Out-Null

function Invoke-Checked([string]$what, [scriptblock]$cmd) {
  & $cmd
  if ($LASTEXITCODE -ne 0) { throw "$what failed (exit $LASTEXITCODE)" }
}

if ($Server) {
  Write-Host '== web app' -ForegroundColor Cyan
  Push-Location "$root\web"
  try {
    Invoke-Checked 'npm install' { npm install --no-audit --no-fund }
    Invoke-Checked 'web build' { npm run build }
  } finally { Pop-Location }

  Write-Host '== hearth-server.exe' -ForegroundColor Cyan
  # The web app and LiveKit are built into the program (see webembed.go, bundle_on.go).
  # webdist/ holds only a placeholder page in git; the real web build goes in
  # for the release build and the placeholder is put back afterwards.
  $webdist = "$root\backend\webdist"
  $placeholder = Get-Content -Raw "$webdist\index.html"
  if (Test-Path $webdist) { Remove-Item -Recurse -Force $webdist }
  Copy-Item -Recurse "$root\web\dist" $webdist
  New-Item -ItemType Directory -Force "$root\backend\bundled" | Out-Null
  Copy-Item "$root\tools\livekit\livekit-server.exe" "$root\backend\bundled\livekit-server.exe"
  Push-Location "$root\backend"
  try {
    Invoke-Checked 'go test' { go test ./... }
    $version = (Get-Content -Raw "$root\desktop\package.json" | ConvertFrom-Json).version
    $flags = "-s -w -X main.version=$version"
    if ($env:UPDATE_REPO) { $flags += " -X main.updateRepo=$env:UPDATE_REPO" }
    Invoke-Checked 'go build' { go build -tags bundle -trimpath -ldflags $flags -o "$release\hearth-server.exe" . }
  } finally {
    Pop-Location
    Remove-Item -Recurse -Force $webdist
    New-Item -ItemType Directory -Force $webdist | Out-Null
    [IO.File]::WriteAllText("$webdist\index.html", $placeholder)
  }
  Copy-Item "$root\tools\livekit\LICENSE" "$release\LICENSE-livekit.txt"
}

if ($Desktop) {
  Write-Host '== desktop app' -ForegroundColor Cyan
  # The installer builder (NSIS) can't handle paths over 260 characters, so
  # build from a copy in a short temporary folder.
  $stage = Join-Path $env:TEMP 'hearth-desktop-build'
  if (Test-Path $stage) { Remove-Item -Recurse -Force $stage }
  robocopy "$root\desktop" $stage /E /NFL /NDL /NJH /NJS /NP /XD "$root\desktop\dist" | Out-Null
  if ($LASTEXITCODE -ge 8) { throw "copying the desktop app failed (robocopy $LASTEXITCODE)" }
  Push-Location $stage
  try {
    Invoke-Checked 'npm install' { npm install --no-audit --no-fund }
    if ($env:UPDATE_REPO) {
      $owner, $repo = $env:UPDATE_REPO -split '/', 2
      Invoke-Checked 'update settings' { npm pkg set build.publish.provider=github "build.publish.owner=$owner" "build.publish.repo=$repo" }
    }
    Invoke-Checked 'electron-builder' { npm run dist }
  } finally { Pop-Location }
  Get-ChildItem "$stage\dist\*.exe" | Where-Object { $_.Name -notlike '*uninstaller*' } | Copy-Item -Destination $release
  Remove-Item "$release\latest.yml", "$release\*.blockmap" -ErrorAction SilentlyContinue
  if ($env:UPDATE_REPO) { Copy-Item "$stage\dist\latest.yml", "$stage\dist\Hearth-Setup-*.blockmap" $release }
  Remove-Item -Recurse -Force $stage
}

Write-Host "`nDone. Files in $release" -ForegroundColor Green
Get-ChildItem $release | Format-Table Name, @{ n = 'MB'; e = { [math]::Round($_.Length / 1MB, 1) } } -AutoSize
