//go:build bundle

package main

import _ "embed"

// Release builds (go build -tags bundle) carry LiveKit inside the program;
// build.ps1 copies it to bundled/ first.
//
//go:embed bundled/livekit-server.exe
var bundledLiveKit []byte
