# TecnoCoin (TEC)

TecnoCoin is an experimental cryptocurrency with a desktop wallet and miner, built on the
Monero codebase. It keeps Monero's privacy design (RingCT transactions and stealth addresses)
and its RandomX proof of work, and replaces the money: a fixed cap of 19,000,000 TEC, a 5%
premine, and a 30 second block target.

**TecnoCoin is a new, early network, running on a single seed node.** There is no listing and
no exchange, and the project sets no price: it runs a peer-to-peer board where people post their
own orders, and the only figure it publishes is an opening reference nobody has traded at.
Nothing here is an offer, a security or a promise of profit, and a balance is not an investment.

- Block 0 pays 950,000 TEC to a single founder address. That is 5% of the cap, it becomes
  spendable after block 60, and it is the only premine. Every mined block pays 100% to the
  miner: no founder cut, no tail emission.
- The software is provided as is, without warranty, under the BSD 3-clause licence.
- Bugs are expected. Report them; do not rely on it.

## Contents

- [The chain in numbers](#the-chain-in-numbers)
- [Emission](#emission)
- [Joining the network](#joining-the-network)
- [Running a node](#running-a-node)
- [Building from source](#building-from-source)
- [The Windows package](#the-windows-package)
- [Swapping on BasicSwap](docs/basicswap-integration.md)
- [Repository layout](#repository-layout)
- [Licence](#licence)

## The chain in numbers

| | |
| --- | --- |
| Ticker | TEC |
| Genesis block hash | `c6e1e0670b25337e9653e04f05dc107f333ec6a59895bc836d007e718ae5a63b` |
| Block time target | 30 seconds |
| Decimals | 11 (1 TEC = 100,000,000,000 atomic units) |
| Supply cap | 19,000,000 TEC |
| Premine | 950,000 TEC in block 0, 5% of the cap, spendable after 60 blocks |
| Block reward | all of it to the miner, no founder cut; the only founder allocation is the 950,000 TEC premine in block 0 |
| Tail emission | none |
| Mined coin unlock | 60 blocks, about 30 minutes |
| P2P / RPC / ZMQ ports | 22580 / 22581 / 22582 |

The genesis block is fixed in `src/cryptonote_config.h`, and CI fails if the checked-in
`GENESIS_TX` stops matching what `src/tecnocoin_genesis` regenerates from the founder public
keys. A node on a different genesis is on a different chain and will not sync.

## Emission

Each block pays

```
(19,000,000 TEC - already generated) / 5,200,000
```

with no floor and no tail emission. The first block after genesis pays 3.4712 TEC
(347,115,384,615 atomic units), and every later block pays the same fixed fraction of what is
still unissued, so the unissued remainder halves about every 3.4 years. Because the genesis
premine counts as already generated, the total can never pass the cap.

In circulation, premine included, at 2,880 blocks a day:

| After | In circulation | Share of the 19,000,000 cap |
| --- | --- | --- |
| 1 year | 4,253,705.67 TEC | 22.4% |
| 2 years | 6,952,731.50 TEC | 36.6% |
| 5 years | 12,430,903.15 TEC | 65.4% |
| 10 years | 16,609,250.23 TEC | 87.4% |
| 20 years | 18,683,341.58 TEC | 98.3% |
| 40 years | 18,994,444.73 TEC | 100.0% |

Those figures come from `tecnocoin/emission_sim.cpp`, a bit-exact integer simulation of the
reward function that CI runs on every build:

```
g++ -O2 -o emission_sim tecnocoin/emission_sim.cpp && ./emission_sim
```

Integer division leaves 5,199,999 atomic units (about 0.00005 TEC) that can never be issued.
The last block with a non-zero reward is block 141,180,708, about 134 years out.

## Joining the network

There is no configuration file and nothing to fill in.

1. Get the Windows package (see [The Windows package](#the-windows-package)) and unpack it into
   a folder.
2. Start `TecnoCoin.exe`. If the package has `TecnoCoin.bat`, that does the same thing and also
   starts the node for you.
3. The app starts `bin\tecnocoind.exe` with `--add-peer 51.21.44.144:22580` and serves the
   interface at <http://127.0.0.1:8899/>.

The node needs outbound TCP to `51.21.44.144:22580`. That single address is the only built-in
entry point: the chain has no DNS seeds, no hardcoded seed list and no DNS checkpoints, so if
that node is down, a new machine cannot find the network.

If a node is already running on `127.0.0.1:22581`, the app uses it instead of starting its own.
Mining and sending transactions are refused until the node is synchronized with the network,
which is why a fresh install shows the chain syncing first.

To point at a different entry point, pass `-peer`:

```
TecnoCoin.exe -peer host.example:22580
```

A hostname works as well as an IP address. The node resolves it once, when it starts, and uses
every address the name returns.

## Running a node

The daemon on its own is enough to relay the chain:

```
tecnocoind --data-dir /var/lib/tecnocoin \
  --p2p-bind-ip 0.0.0.0 --p2p-bind-port 22580 \
  --rpc-bind-ip 127.0.0.1 --rpc-bind-port 22581 \
  --no-igd --non-interactive --add-peer 51.21.44.144:22580
```

Only the p2p port should be public; the RPC port stays on the loopback interface.
`docs/seed/seed-node-setup.sh` installs this as a systemd service on Ubuntu 24.04 (it also
sets the ZMQ port and log level) and opens TCP 22580 in the local firewall.

To check you are on the right chain, ask the node for block 0 and compare the hash with the one
above, for example with `get_block_header_by_height` at height 0 on the daemon RPC at
`127.0.0.1:22581`.

## Building from source

Four submodules (RandomX, rapidjson, supercop, trezor-common) are pinned by commit, so start
with:

```
git submodule update --init --recursive
```

### Linux

The sequence CI runs on Ubuntu 22.04 (`.github/workflows/build.yml`):

```
sudo apt-get install -y build-essential cmake pkg-config libboost-all-dev libssl-dev \
  libzmq3-dev libunbound-dev libsodium-dev libunwind8-dev liblzma-dev libreadline6-dev \
  libexpat1-dev libpgm-dev libhidapi-dev libusb-1.0-0-dev libprotobuf-dev \
  protobuf-compiler libudev-dev ccache python3

cmake -S . -B build -DCMAKE_BUILD_TYPE=Release -DBUILD_TESTS=OFF
cmake --build build -j$(nproc) --target daemon simplewallet wallet_rpc_server
```

The binaries land in `build/bin`: `tecnocoind`, `tecnocoin-wallet-cli` and
`tecnocoin-wallet-rpc`. The genesis tool is a separate target, `tecnocoin_genesis_tool`.

### Windows

CI builds it on `windows-latest` inside MSYS2, UCRT64 environment
(`.github/workflows/windows.yml`). Install the `mingw-w64-ucrt-x86_64` toolchain and cmake plus
the zeromq, libsodium, hidapi, unbound, boost and openssl packages, then:

```
cmake -S . -B build -G "Unix Makefiles" -DCMAKE_BUILD_TYPE=Release -DBUILD_TESTS=OFF \
  -DSTATIC=ON -DUSE_DEVICE_TREZOR=OFF -DARCH=x86-64
cmake --build build -j$(nproc) --target daemon simplewallet wallet_rpc_server
```

The wallet links ICU and iconv dynamically, so the non-system DLLs from the UCRT64 tree have to
travel next to the exes.

### The desktop app

The app is a Go program in `desktop/`, Go 1.21 or newer:

```
cd desktop
go build -trimpath -ldflags "-H=windowsgui -s -w" -o TecnoCoin.exe .
```

It looks for `tecnocoind` and `tecnocoin-wallet-rpc` in `bin\` next to the exe, so put them
there before packaging.

## The Windows package

The current Windows package is release v16:

- Release page: [github.com/TecnoCoin/tecnocoin/releases/tag/v16](https://github.com/TecnoCoin/tecnocoin/releases/tag/v16)
- Download: [TecnoCoin-v16-windows.zip](https://github.com/TecnoCoin/tecnocoin/releases/download/v16/TecnoCoin-v16-windows.zip)

The package is also produced by the two CI workflows and can be built by hand with the steps
above:

- `windows.yml` builds the node and the wallet CLI and packages them with the launcher scripts.
- `desktop.yml` builds the app and packages it with the node and wallet service binaries.

What the published package contains:

```
TecnoCoin.exe            the app
TecnoCoin.bat            launcher: starts the node, then the app
README-AR.md             Arabic guide
README-EN.md             English guide
icon.ico                 program icon
bin\tecnocoind.exe       the node
bin\tecnocoin-wallet-rpc.exe   the wallet service
```

## Repository layout

| Path | What is in it |
| --- | --- |
| `src/` | the daemon, wallets, p2p and consensus code |
| `desktop/` | the Go desktop app (wallet and miner interface) |
| `tecnocoin/` | project scripts: CI test, emission simulation, genesis tool, launch notes |
| `docs/` | network and launch notes, and the upstream Monero README for other platforms |
| `windows/` | launcher scripts and Windows notes |
| `site/` | source of the download page |
| `.github/workflows/` | build, windows, desktop, linux-portable and diagnostics jobs |

## Licence

BSD 3-clause, the same licence as Monero. The Monero copyright notice stays in `LICENSE`, and
the project's own copyright line sits alongside it.
