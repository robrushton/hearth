# Starts LiveKit (dev mode) and the Hearth backend in their own windows,
# building the backend and frontend first. Then open http://localhost:8080
# or run the desktop app:  cd desktop; npm start
$ErrorActionPreference = 'Stop'
$root = $PSScriptRoot

Push-Location "$root\web";     npm install; npm run build; Pop-Location
Push-Location "$root\backend"; go build -o hearth-server.exe .; Pop-Location

$lk = Get-Command livekit-server -ErrorAction SilentlyContinue
$lkPath = if ($lk) { $lk.Source } else { "$root\tools\livekit\livekit-server.exe" }

Start-Process -FilePath $lkPath -ArgumentList '--dev' -WorkingDirectory $root
$env:HEARTH_DEV = "1"  # dev settings: plain HTTP on :8080, the separate LiveKit above
Start-Process -FilePath "$root\backend\hearth-server.exe" -WorkingDirectory "$root\backend"
Write-Host "LiveKit on ws://localhost:7880, Hearth on http://localhost:8080"
