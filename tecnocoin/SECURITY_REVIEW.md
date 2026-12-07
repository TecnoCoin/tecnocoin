# TecnoCoin security review of the changes against Monero v0.18.5.1

Scope: `git diff de3de8b..HEAD`, i.e. every line that differs from the upstream Monero
v0.18.5.1 tree imported in the first commit. 26 files, 613 insertions, 587 deletions.
Everything not listed here is unmodified upstream Monero code.

This review covers the code we changed. It is not an audit of Monero itself
(RandomX, RingCT, CLSAG, bulletproofs+, the P2P handshake and encryption are
untouched upstream code).

## 1. Consensus changes

### 1.1 Supply cap and emission (`cryptonote_config.h`, `cryptonote_basic_impl.cpp`)
- `MONEY_SUPPLY = 19,000,000 * 10^11 = 1.9e18` atomic units, `COIN = 10^11`, 11 decimals.
  Chosen so the cap fits in `uint64_t` (19e18 would overflow at 12 decimals).
- `get_block_reward` replaced with `(MONEY_SUPPLY - already_generated_coins) / 5,200,000`,
  zero when `already_generated_coins >= MONEY_SUPPLY`. `FINAL_SUBSIDY_PER_MINUTE = 0` (no tail).
- `static_assert` ties emission to the 30 s target.
- Integer division truncates: the last block leaves a remainder below one atomic unit per
  block, so the sum stops just under the cap. Simulation over 141,180,708 blocks ends at
  18,999,999.99995 TEC, never above the cap.
- `already_generated_coins` includes the genesis premine, so the premine cannot push the
  total past the cap.
- Risk accepted: with a fixed divisor the last TEC is emitted asymptotically, so the chain
  has a long tail of dust-sized rewards. This is the intended "slower curve, no tail
  emission" behaviour.

### 1.2 Genesis premine (`blockchain.cpp`, `cryptonote_config.h`)
- `validate_miner_transaction` has one added branch, gated on
  `miner_tx_height == 0 && already_generated_coins == 0`. It requires exactly one output,
  an amount exactly equal to `GENESIS_PREMINE_ATOMIC` (950,000 TEC), and `fee == 0`;
  otherwise the block is rejected. It sets `base_reward = money_in_use` and returns.
- No other block can take this branch: the gate is the height in the coinbase input plus a
  zero `already_generated_coins`, which is only true for the first block of a chain.
- `GENESIS_TX` is a fixed blob produced by `src/tecnocoin_genesis`. It is a version 2
  transaction with a plain amount output (`RCTTypeNull`), which is what a coinbase may
  carry, and `unlock_time = 60` so the premine is spendable only after block 60.
- Founder view key is not part of consensus: the chain only stores the output key; scanning
  is a wallet-side operation. The founder spend key appears nowhere in consensus code.
- **Done 2026-12-04:** the founder keys in `src/tecnocoin_genesis/main.cpp` are now the real
  founder public keys, `GENESIS_TX` was regenerated, and the test key files were removed. The
  old test secrets remain in git history; treat them as burned. Still open: confirm by hand,
  with the real founder wallet, that the premine shows at height 0 (CI skips that check
  because the founder seed is not in the repo).

### 1.3 Hard forks (`hardforks.cpp`)
- Mainnet table is `{1, 0, 0, 0}` and `{16, 1, 0, 1764720000}`, `version_1_till = 0`.
  Version 1 exists only so `HardFork::check` accepts the genesis block (it is mined as
  version 1); every feature fork through v16 (RandomX, CLSAG, bulletproofs+, view tags)
  is active from block 1 with threshold 0, so there is no voting period.
- The table is not dense. `wallet2::check_block_hard_fork_version` was rewritten to look
  the version up and bound it by the next higher version's height instead of indexing
  `wallet_hard_forks[hf_version - 1]`. Without that change the wallet rejected block 1
  (out-of-date daemon error) and could not sync.
- Testnet and stagenet tables are untouched upstream Monero tables. They are only reachable
  by running with `--testnet`/`--stagenet`, and those chains have different genesis blocks,
  so they cannot be confused with the TecnoCoin chain.

### 1.4 Difficulty (`cryptonote_config.h`)
- Target 30 s for both v1 and v2. `DIFFICULTY_WINDOW` 2880 (24 h at 30 s),
  `DIFFICULTY_LAG` 60, `DIFFICULTY_CUT` 240. The window covers the same wall-clock span as
  Monero's 720 x 120 s.
- The algorithm itself (`next_difficulty` in `difficulty.cpp`) is upstream and unmodified.
  Simulated with the real function: 6000 blocks average 30.05 s, and after a 5x hashrate
  jump or a drop to 2500 H/s it re-settles within the window (9.26 s -> 29.18 s, and
  76.72 s -> 29.03 s).

## 2. Isolation changes
- `NETWORK_ID` replaced, so TecnoCoin nodes cannot complete a handshake with Monero nodes.
- `CRYPTONOTE_NAME = "tecnocoin"`, mainnet address prefixes 156/157/158 (two-byte varint,
  every address starts with `T`), P2P/RPC/ZMQ ports 22580/22581/22582.
- DNS seed nodes, hardcoded seed node IPs, mainnet compiled-in checkpoints and DNS
  checkpoints are all disabled for mainnet. The Monero checkpoint arrays still exist in
  `checkpoints.cpp` but are never consulted: `blocks.cpp` maps MAINNET to a length of 0 and
  `checkpoints.cpp` returns early for MAINNET.
- Consequence to be aware of: a fresh node has no way to find peers on its own. Peers must
  be given with `--add-exclusive-node`/`--add-peer`, and there is no checkpoint protection
  against a long-range reorg until real checkpoints are added after launch.

## 3. Wallet changes
- `should_skip_block`: block 0 is never skipped. The genesis block carries timestamp 0,
  and a wallet restored from keys gets creation time 2014-04-15, so upstream's
  timestamp-based skip silently dropped the premine. Fixed in the wallet only; no
  consensus effect.
- `check_block_hard_fork_version`: lookup instead of index (see 1.3).

## 4. Build and CI changes
- The three upstream workflows were replaced by a single `build.yml` (depends/gitian
  workflows removed). The build is a normal CMake build of the daemon, CLI wallet, RPC
  wallet and the two TecnoCoin tools.
- Binary names changed to `tecnocoind`, `tecnocoin-wallet-cli`, `tecnocoin-wallet-rpc`.
- CI runs: genesis tool (address prefix, round trip, GENESIS_TX regenerated and compared),
  difficulty simulation against the real `next_difficulty`, emission simulation, and a full
  integration test (node from scratch, mining, founder balance, two-node sync).

## 5. Known limitations before a real launch
1. Founder keys: replaced with the real founder public keys on 2026-12-04 and the test key
   files deleted (the old test secrets stay in git history). The premine-at-height-0 check
   must be done by hand with the real founder wallet; CI skips it.
2. No checkpoints: peers come from the single seed node, and reorg protection is manual.
3. Fees are unchanged in atomic units while `COIN` is 10x smaller, so a fee is 10x larger
   in TEC terms than the same fee was in XMR. Intentional so far, but it should be a
   conscious choice before launch.
4. The premine is unspendable until block 60 by design (`unlock_time = 60`).
5. Ring size is 16, but early on there are fewer than 16 distinct decoys. Upstream
   `wallet2` pads the shortfall by repeating outputs, so a ring at low height contains
   duplicates (measured at height ~70: 16 ring members, 12 distinct). This is stock
   behavior, not a change of ours, but it means early transactions have weaker privacy
   than a chain with history. Worth telling early users, and worth watching until the
   output set is large enough to fill rings.
6. This review covers our diff only. A third-party audit of the full tree is still the
   right step before real money is involved.
7. Address strings are longer than Monero's: 97 characters for main and subaddresses
   (Monero 95) and 108 for integrated addresses (Monero 106), measured in CI. The extra
   length comes from the `T` prefix encoding to a longer base58 string, not from a different
   key layout. Software that hard-codes Monero's lengths (some wallets, exchanges and
   libraries validate 95/106) will reject TecnoCoin addresses until it is updated, so every
   integration point has to be told.
8. Early spends are more traceable than the ring size suggests. The premine is one output,
   and while the chain is young rings are padded with duplicated decoys (item 5), so a spend
   of that output is close to identifiable. Moving the premine early advertises the founder's
   transaction graph. This is a policy consideration for launch, not a code defect.
9. Naming and licensing. Upstream Monero is BSD 3-clause; the notice and copyright lines are
   kept in `LICENSE` and the top-level `README.md`, which is required. The chain and the
   software must be presented as TecnoCoin, not as Monero or as a Monero Project release.
10. CI is a smoke test, not a rehearsal. The integration test runs about 12 minutes on a
   shared 4 vCPU / 7 GB runner with fixed difficulty 10, one mining thread, and loopback
   peers. It does not exercise real difficulty, multi-day soak, non-loopback peers, or
   restore-from-seed. `REHEARSAL.md` lists what real hardware has to cover.
