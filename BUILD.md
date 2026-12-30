# Lumen 1.2

Build with Go 1.24.4 or newer for Windows amd64. Go downloads the pinned
dependencies on the first build. The GUI uses the system WebView2 runtime.
The embedded icon and manifest are included as a prebuilt resource object.

## Build in PowerShell

    $env:GOOS = "windows"
    $env:GOARCH = "amd64"
    $env:CGO_ENABLED = "0"
    go mod download
    go mod verify
    go test ./...
    go vet ./...
    go build -buildvcs=false -trimpath -ldflags "-H=windowsgui -s -w" -o Lumen.exe .
    $webview = go list -m -f '{{.Dir}}' github.com/jchv/go-webview2
    Copy-Item "$webview\webviewloader\sdk\x64\WebView2Loader.dll" .

For a resource rebuild, run the following before building the executable.

    go run github.com/akavel/rsrc@v0.10.2 -arch amd64 -ico Lumen.ico -manifest Lumen.manifest -o lumen_windows_amd64.syso

For Linux engine tests run 'go test -race ./...'. The Linux-only fixture
publishes by creating a hard link. The Windows build uses MoveFileW.

## Structure

- engine.go handles the portable copy algorithm, reconciliation and recovery.
- deletions.go implements recovery, approval records and content checks.
- queue_windows.go schedules local changes and phone operations.
- library.go filters, sorts and pages metadata.
- phone_windows.go uses the Windows Portable Devices COM API and IStream.
- native_windows.go handles the folder dialog, Shell thumbnail provider,
  default apps, free space and the window close guard.
- app_windows.go owns the USB monitor, paired-device rule, WebView2 bridge,
  state and single-job queue. ui.html is embedded, with inline SVG graphics.
- START-HERE.txt describes operation and limitations.

## Physical verification

Connect the phone, enable file transfer and compare the folders against File
Explorer. Check a photo, screenshot, document and large video. Confirm that
selecting photos alone skips videos and that a second update produces zero
new files. Add a screenshot, reconnect and check that auto-update adds only
the new item. Check default-app opening, size toggles, cancellation and
unplug recovery on a disposable test folder.

For linked deletion tests use disposable copies. Check offline selection,
cancellation and restore before connecting. Change one queued test file on the
phone and confirm that Lumen keeps it. Approve a disposable original, reconnect
with auto-backup off and verify the phone result and PC recovery copy.

For the branding and device-selection browser smoke test on Linux, install
Playwright and @sparticuz/chromium@131 locally (test-only packages), then run
`node test-ui.cjs`. The test uses a mock desktop bridge and simulated devices;
it does not issue native USB operations.
