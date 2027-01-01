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
param([switch]$Server, [switch]$Desktop, [string]$OutputDirectory = 'release')
$ErrorActionPreference = 'Stop'
$root = $PSScriptRoot
$release = [IO.Path]::GetFullPath((Join-Path $root $OutputDirectory))
$version = (Get-Content -Raw "$root/desktop/package.json" | ConvertFrom-Json).version
if (-not $Server -and -not $Desktop) { $Server = $true; $Desktop = $true }
New-Item -ItemType Directory -Force $release | Out-Null

Copy-Item "$root/LICENSE" "$release/LICENSE-Hearth.txt"

function Invoke-Checked([string]$what, [scriptblock]$cmd) {
  & $cmd
  if ($LASTEXITCODE -ne 0) { throw "$what failed (exit $LASTEXITCODE)" }
}

if ($Server) {
  # Keep the checkout, local data and embedded placeholder untouched.
  $stage = Join-Path $env:TEMP ("ht-" + [guid]::NewGuid().ToString('N').Substring(0, 12))
  New-Item -ItemType Directory -Path $stage | Out-Null
  try {
    Copy-Item "$root/LICENSE" "$stage/LICENSE"
    Write-Host '== web app' -ForegroundColor Cyan
    New-Item -ItemType Directory -Path "$stage/web", "$stage/backend", "$stage/backend/bundled" | Out-Null
    foreach ($name in 'src','public','index.html','package.json','package-lock.json','vite.config.js') {
      Copy-Item "$root/web/$name" "$stage/web" -Recurse
    }
    Push-Location "$stage/web"
    try {
      Invoke-Checked 'web dependencies' { npm.cmd ci --no-audit --no-fund }
      Invoke-Checked 'web build' { npm.cmd run build }
    } finally { Pop-Location }

    Write-Host '== hearth-server.exe' -ForegroundColor Cyan
    Copy-Item "$root/backend/*.go", "$root/backend/*.syso", "$root/backend/go.mod", "$root/backend/go.sum" "$stage/backend"
    Copy-Item -Recurse "$stage/web/dist" "$stage/backend/webdist"
    Copy-Item "$root/tools/livekit/LICENSE" "$stage/backend/webdist/LICENSE-livekit.txt"
    if ((Get-FileHash "$stage/backend/webdist/LICENSE-Hearth.txt").Hash -ne (Get-FileHash "$root/LICENSE").Hash) {
      throw 'Embedded web license differs from LICENSE'
    }
    Copy-Item "$root/tools/livekit/livekit-server.exe" "$stage/backend/bundled"
    Push-Location "$stage/backend"
    try {
      Invoke-Checked 'go test' { go test ./... }
      $flags = "-s -w -X main.version=$version"
      if ($env:UPDATE_REPO) { $flags += " -X main.updateRepo=$env:UPDATE_REPO" }
      Invoke-Checked 'go build' { go build -tags bundle -trimpath -ldflags $flags -o "$release/hearth-server.exe" . }
    } finally { Pop-Location }
    Copy-Item "$root/tools/livekit/LICENSE" "$release/LICENSE-livekit.txt"
  } finally {
    if ((Resolve-Path -LiteralPath $stage).Path -eq $stage) { Remove-Item -LiteralPath $stage -Recurse -Force }
  }
}

if ($Desktop) {
  Write-Host '== desktop app' -ForegroundColor Cyan
  # The installer builder (NSIS) can't handle paths over 260 characters, so
  # build from a copy in a short temporary folder.
  $stage = Join-Path $env:TEMP ("ht-" + [guid]::NewGuid().ToString('N').Substring(0, 12))
  New-Item -ItemType Directory -Path $stage | Out-Null
  try {
    Copy-Item "$root/LICENSE" "$stage/LICENSE"
    New-Item -ItemType Directory -Path "$stage/desktop" | Out-Null
    Get-ChildItem "$root/desktop" | Where-Object { $_.Name -notin "node_modules","dist" } | Copy-Item -Destination "$stage/desktop" -Recurse
    Push-Location "$stage/desktop"
    try {
      Invoke-Checked 'desktop dependencies' { npm.cmd ci --no-audit --no-fund }
      if ($env:UPDATE_REPO) {
        $owner, $repo = $env:UPDATE_REPO -split '/', 2
        Invoke-Checked 'update settings' { npm.cmd pkg set build.publish.provider=github "build.publish.owner=$owner" "build.publish.repo=$repo" }
      }
      Invoke-Checked 'electron-builder' { npm.cmd run dist }
      if ((Get-FileHash 'dist/win-unpacked/resources/LICENSE-Hearth.txt').Hash -ne (Get-FileHash "$root/LICENSE").Hash) {
        throw 'Desktop package license differs from LICENSE'
      }
      $files = @("Hearth-Setup-$version.exe", "Hearth-Portable-$version.exe")
      if ($env:UPDATE_REPO) {
        Invoke-Checked 'verify update metadata' { node release-files.js }
        $files += @('latest.yml', "Hearth-Setup-$version.exe.blockmap")
      } elseif (Test-Path "$release/latest.yml") {
        throw 'Existing update metadata in output folder. Set -OutputDirectory to a fresh folder.'
      }
      foreach ($file in $files) { Copy-Item "dist/$file" $release }
    } finally { Pop-Location }
  } finally {
    if ((Resolve-Path -LiteralPath $stage).Path -eq $stage) { Remove-Item -LiteralPath $stage -Recurse -Force }
  }
}

Write-Host "`nDone. Files in $release" -ForegroundColor Green
Get-ChildItem $release | Format-Table Name, @{ n = 'MB'; e = { [math]::Round($_.Length / 1MB, 1) } } -AutoSize
