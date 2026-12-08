# How a Windows binary gets built (no .exe exists yet)

Upstream Monero's own documented way to build Windows binaries is the MinGW toolchain inside
MSYS2, on Windows. The steps below are the upstream README steps; the same toolchain is
preinstalled on GitHub's `windows-latest` runners, so the same recipe works in CI.

## On a Windows PC with MSYS2 (documented upstream path)

1. Install MSYS2 (64-bit Windows 10 or newer).
2. Open the "MSYS2 MSYS" shell and install the toolchain:
   `pacman -S mingw-w64-x86_64-toolchain make mingw-w64-x86_64-cmake mingw-w64-x86_64-boost mingw-w64-x86_64-openssl mingw-w64-x86_64-zeromq mingw-w64-x86_64-libsodium mingw-w64-x86_64-hidapi mingw-w64-x86_64-unbound mingw-w64-x86_64-rust`
3. Open the "MSYS2 MINGW64" shell, go to the source folder, then:
   `cmake -S . -B build -G "Unix Makefiles" -DCMAKE_BUILD_TYPE=Release`
   `cmake --build build -j4`
4. The binaries land in `build/bin`: `tecnocoind.exe`, `tecnocoin-wallet-cli.exe`,
   `tecnocoin-wallet-rpc.exe`.

Effort: the download is a few hundred MB and the build is tens of minutes on a normal PC, much
longer on a weak one. It needs about 10 GB of free disk.

## In CI (GitHub Actions)

A `windows-latest` job can run the same MSYS2 steps and upload `build/bin/*.exe` as an
artifact, which is what the Windows package needs. It is a real job, not a one-line addition:
the toolchain install and the build take most of an hour, and it should be a separate job so a
Windows failure does not block the Linux test suite.

## What can be done right now, without a Windows build

- Generate the founder wallet on any Linux machine with the existing binary, using the same
  offline steps; the resulting address is identical whichever platform made it.
- Or use WSL on his PC: same steps, inside the WSL shell.
The founder wallet only has to be generated once, offline. Mining and node running are what
really need the Windows binaries.
