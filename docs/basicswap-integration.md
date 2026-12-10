# Adding TecnoCoin to BasicSwap

TecnoCoin (TEC) is a Monero fork: RingCT transactions, stealth addresses and
RandomX proof of work, with its own emission schedule and a 30 second block
target. It keeps Monero's address encoding and the same wallet RPC API
generation (the wallet reports version 65567, the 0.18 line), and it differs in
network parameters: its own address prefixes, its own ports, 11 decimals.
Because it speaks the same protocol as Monero, it can be added to BasicSwap the
way Wownero was, as an XMR-based coin.

The pull request is here: https://github.com/basicswap/basicswap/pull/911

## Why the patch is small

BasicSwap already has a path for coins that are Monero with different
parameters. Wownero is the example. A coin on that path gets the swap protocol
code unchanged: the adaptor script logic, the transaction building, the wallet
calls, all of it comes from `XMRInterface` and `XMRPrepare`. What is left to
write is the coin definition, the release and extraction module, and every
place where BasicSwap enumerates XMR-family coins by name or by id.

The patch touches 21 files: four new ones under `basicswap/interface/tec/`, one
new test file, and registration points in 16 existing files. Every edit to an
existing file is additive: a new branch, a widened tuple, or a new dict entry
keyed `tecnocoin` or `TEC`. No existing coin's behaviour changes, which is the
property that makes a patch like this reviewable.

## The four files

| File | What it holds |
| --- | --- |
| `__init__.py` | marks the package |
| `chainparams.py` | network parameters and amount bounds |
| `tec.py` | `TECInterface(XMRInterface)`: coin id, decimals, spendable depth, input cap |
| `core.py` | `TECPrepare(XMRPrepare)`: release download, hash check, extraction, daemon config segment |

The registration points are where the real work is. `basicswap/chainparams.py`
gets `Coins.TEC = 22` and membership in `scriptless_coins` and `xmr_based_coins`.
`basicswap.py` gets a factory branch and the XMR chain-state poller.
`bin/prepare.py` gets the prepare module, the `known_coins` entry, the three
string checks that decide whether a coin is Monero-family, the config segment,
and restore height plumbing (`--tecrestoreheight`). `bin/run.py` gets the daemon
and wallet config filenames. `http_server.py`, `ui/page_settings.py`, two
templates and the static JS maps get TEC entries so the UI does not fall over
when a coin it does not recognise appears.

## What the chain parameters had to encode

Read from TecnoCoin's `src/cryptonote_config.h` at tag `v17` (`ea6739b`):

| Parameter | Value |
| --- | --- |
| Block target | 30 s (`DIFFICULTY_TARGET_V2 30`) |
| Mainnet address prefix | 156 |
| Mainnet integrated prefix | 157 |
| Mainnet subaddress prefix | 158 |
| Testnet prefixes | 53 / 54 / 63 |
| Mainnet P2P / RPC / ZMQ | 22580 / 22581 / 22582 |
| Testnet P2P / RPC / ZMQ | 28080 / 28081 / 28082 |
| Decimals | 11 |
| Money unlock window | 60 blocks |
| Default tx spendable age | 10 blocks |

Two of these have consequences beyond a config value.

**The address is 97 characters, not Monero's 95.** The mainnet prefix is 156,
which does not fit in one byte, so it is encoded as a two-byte varint. Any code
that assumes a Monero address is 95 characters, or that slices an address at
fixed offsets, is wrong for TEC. The patch does not add a length constant
anywhere: it uses the interface's own encode and validate paths, which already
handle a two-byte prefix. That is also how the address below was accepted by
BasicSwap's own `isValidAddress()`.

**The decimals are 11, the same as Wownero.** That matters for the amount
scaling in offers and for the UI, where a wrong decimal count turns a 1,000 TEC
offer into a 1,000,000,000 one.

## Judgement call one: 20 confirmations at a 30 second target

This is the number that decides how long a counterparty waits, so it is worth
showing the arithmetic rather than the answer.

BasicSwap's confirmation allowance is
`blocks_confirmed * blocks_target * CONFIRM_INTERVAL_MULTIPLE`, and the multiple
is 3 (`multibid.py:44`).

- Monero: 3 blocks at 120 s, allowance 1,080 s.
- Wownero: 2 blocks at 300 s, allowance 1,800 s.
- TEC with `blocks_confirmed = 20`: 20 at 30 s, allowance 1,800 s.

So TEC gets the same wall-clock margin as the coin this integration is modelled
on, at six times the block count. The block count is the part that protects
against a reorganisation: 20 blocks is 10 minutes of TEC history that a
counterparty does not have to accept as final, against Wownero's 10 minutes as
well. Lowering it to something that looks proportionate to Monero's 3 would cut
the allowance to 270 seconds, which is not enough for a chain where a reorg is
cheap.

`depth_spendable` is also 20, in `tec.py`. BasicSwap will not spend a coin B
output until it is that deep, and it has to be at least `blocks_confirmed`, or a
swap could spend an output the other side does not yet treat as confirmed. The
unit test asserts that relationship, so a later edit that lowers one without the
other fails the build.

The offer `lock_value` stays at the 48 hour default. The case for lowering it
for TEC is faster offers and less capital tied up, but the lock window is what
protects the party that locks second when the chain moves under them, and that
matters more on a chain with few miners, not less. 48 hours sits between the 2
hour minimum sequence lock and the 96 hour cap, and needs no change.

## Judgement call two: 1,000 TEC per swap

`max_amount` is 1,000 TEC. Wownero allows 10,000,000.

The reasoning is about the size of a target, not about the size of the coin. A
small chain with a handful of miners can be reorganised by someone with modest
hardware. The size of a single swap is what decides whether attempting that is
worth it: 1,000 TEC keeps one swap small enough that a reorg is not obviously
profitable. The cap should be raised only with evidence that hashrate is
distributed, and `min_amount` should move with it if the price moves.

Both of these, plus `blocks_confirmed` and `depth_spendable`, are judgement
calls, not values read from TecnoCoin's source. They are written into the code
with the reasoning next to them, so a reviewer can disagree with the number and
see the argument.

## What was checked, and how

Against the real `v17` Linux release, with the daemon running `--offline` on
mainnet at height 1 and no peers contacted:

- The Linux archive hash matched its line in `SHA256SUMS-linux.txt`. The
  binaries keep Monero's version banner and carry RPATH `$ORIGIN/lib`, so
  extraction has to unpack the bundled `lib/` beside the binaries or the daemon
  does not start.
- The config segment the patch generates was passed straight into
  `TECInterface(coin_settings, "mainnet")`, the same way `basicswap.py` builds a
  coin client. `getChainHeight()` returned 1.
- `openWallet` succeeded against a live `tecnocoin-wallet-rpc`, and
  `getMainWalletAddress()` returned
  `T6UBnAhpihd4ztsoYsynypAQXkc3Cg9X5FXBdm89eb5vgTQYXvjNgxZJkgqB7f7qws3s7WXFf92AfWhoGmtaGKwa2Cpwtkfwh`,
  which BasicSwap's `isValidAddress()` accepts.
- On a clean checkout with only this patch applied, all 19 `unittest` cases in
  `tests/unit/test_tec_chainparams.py` pass, `import basicswap.basicswap`
  succeeds, and the edited modules compile. The tests need no node and no
  network, only the repository's own requirements.

## What is not verified

This list is the part of the patch most worth reading critically.

Unverified values:

1. **Wallet RPC port 22583.** TecnoCoin does not change Monero's wallet RPC
   default of 18083, and its own start scripts pass the port on the command
   line. 22583 was chosen to sit beside the daemon's 22581 and ZMQ 22582 without
   colliding with a local Monero install. It is overridable with
   `TEC_WALLET_RPC_PORT`. BasicSwap writes this port into the wallet config it
   generates, so it only has to match what the wallet is started with.
2. **Windows archive layout.** The zip was not inspected. Extraction flattens
   every `.exe` and `.dll` into the bin directory, which works for the usual
   Monero-style layout, but this is untested.
3. **No macOS or arm64 package exists.** `getReleaseAssets` raises for both
   rather than guessing a filename. An operator on those platforms has to build
   from source and set `TEC_BINDIR`.
4. **No regtest genesis.** TecnoCoin's config has mainnet, testnet and stagenet
   sections and no regtest section, so the regtest parameters in this patch are
   copies of testnet and are placeholders. This is why a full automated swap
   test is not possible today.
5. **No GPG signature on any release.** `SHA256SUMS-linux.txt` is a plain file,
   not a clearsigned document. Matching a hash proves the archive is the one
   that file describes, not who built it. `verifyCoreSignature` therefore
   refuses to install unless the operator sets `TEC_ALLOW_UNSIGNED_BINARIES=1`,
   and logs a warning when they do.
6. **No market price.** No exchange quotes TEC and no oracle in BasicSwap's list
   covers it, so `rate_ids` is empty and the UI price fields stay blank. Offers
   have to be priced by hand and the UI will not show a USD value for a TEC leg.

Not run at all:

1. **A full swap between two parties.** Nothing here has made an offer, taken
   one, or completed a swap. The protocol code is inherited unchanged, but
   "inherited from Monero" is an argument, not a test result.
2. **A synced chain.** Every check above ran on a genesis-only daemon. Restore
   height 0 is fine for a chain this short, but the first real wallet sync is
   unverified, as is how long it takes.
3. **`generate_from_keys` and the swap wallet path.** The patch never created a
   wallet the way BasicSwap does at swap time, deterministically from keys. The
   wallet RPC supports it; it was not exercised.
4. **`SEQUENCE_LOCK_BLOCKS` and the adaptor script path.** Testing the timelock
   branch needs a chain you can mine at will. With no regtest genesis, that has
   to wait for the TecnoCoin project to add one, or for two real testnet nodes
   and a miner.
5. **Reorg behaviour.** The 20 block depth is reasoned, not observed. Watching a
   real reorg, or measuring how cheaply one can be produced, would replace the
   reasoning with evidence.
6. **The managed daemon path.** The config segment was proven, but the full path
   where BasicSwap writes `tecnocoind.conf` and `tecnocoin-wallet-rpc.conf` and
   starts and supervises both binaries was not run end to end.

Two things are left out on purpose. There are no Dockerfiles or compose
fragments, so the Docker deployment path cannot include TEC yet, and a
half-wired docker path is worse than none. There is also no coin icon in
`static/images/coins/`, so the UI falls back to text.

## Running the checks

The change is available as a mailbox patch, which keeps the project commit
identity, or as a plain diff:

```
git am 0001-basicswap-tec-integration.patch
git apply basicswap-tec-integration.diff
python3 -m unittest tests.unit.test_tec_chainparams -v
```

The tests use `unittest` from the standard library, but the repository's own
`requirements.txt` has to be installed for the interface import to resolve.

## For reviewers

The numbers worth arguing with are `blocks_confirmed`, `depth_spendable` and
`max_amount`, and the reasoning for each is in the code beside it. The parts
worth checking hardest are the registration points, because they are edits to
files that other coins already use, and the extraction path, because the release
layout is the part that was least verified.
