# Putting TecnoCoin Desktop in CI

The app is plain Go with no third-party modules, so a Windows runner builds it without any extra toolchain.

## What has to be in the repo

```
desktop/
  go.mod
  main.go backend.go real.go demo.go selftest.go proc_windows.go proc_other.go
  rsrc_windows_amd64.syso     # the app icon resource (see below)
  icon.ico
  web/                        # index.html style.css app.js logo.png logo-64.png favicon.png
  README-AR.md
```

`rsrc_windows_amd64.syso` embeds `icon.ico` into the exe so Explorer and the taskbar show the coin logo.
It was generated with:

```
go install github.com/akavel/rsrc@latest
rsrc -ico icon.ico -o rsrc_windows_amd64.syso
```

Commit the `.syso`. Regenerate it only when `icon.ico` changes; the build itself needs no network.
The `_windows_amd64` suffix keeps it out of Linux and macOS builds.

## Workflow job

```yaml
  desktop-windows:
    runs-on: windows-latest
    steps:
      - uses: actions/checkout@v4
      - uses: actions/setup-go@v5
        with:
          go-version: '1.21'
      - name: Vet and self test
        working-directory: desktop
        run: |
          go vet ./...
          go run . -selftest
      - name: Build the app
        working-directory: desktop
        run: go build -trimpath -ldflags "-H=windowsgui -s -w" -o TecnoCoin.exe .
      - name: Download the node and wallet binaries
        uses: actions/download-artifact@v4
        with:
          name: tecnocoin-windows-binaries   # the artifact from the existing Windows build job
          path: desktop/bin
      - name: Package
        working-directory: desktop
        run: |
          New-Item -ItemType Directory -Force -Path package\bin | Out-Null
          Copy-Item TecnoCoin.exe package\
          Copy-Item README-AR.md, icon.ico package\
          Copy-Item bin\tecnocoind.exe, bin\tecnocoin-wallet-rpc.exe package\bin\
          Compress-Archive -Path package\* -DestinationPath TecnoCoin-win64.zip -Force
      - uses: actions/upload-artifact@v4
        with:
          name: tecnocoin-desktop-win64
          path: desktop/TecnoCoin-win64.zip
```

## Notes

- `-H=windowsgui` builds a GUI binary: no console window appears when the user double-clicks it.
- `go run . -selftest` runs 19 checks against in-process stub daemons, so it needs no node binary and no network. It prints `SELFTEST PASSED` and exits 0.
- The packaged folder layout the app expects is `TecnoCoin.exe` beside `bin\tecnocoind.exe` and `bin\tecnocoin-wallet-rpc.exe`. It also finds them in the current folder or via `TECNOCOIN_HOME`.
- `go vet` must stay clean; the build has no other dependencies.
- Ports used at runtime: 22580 p2p, 22581 node RPC, 22590 wallet RPC, plus a random local port for the interface. Only the p2p port listens beyond 127.0.0.1.
