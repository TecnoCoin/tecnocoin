# Rehearsal plan and hardware requirements

CI is a smoke test. It proves that the chain, the wallets and the p2p code work, and it
does not prove that the network behaves under real mining. This file records what CI
actually does, what it costs in memory, and what a real rehearsal has to cover on real
hardware.

## What CI runs today

`.github/workflows/build.yml` on a shared GitHub runner:

- cold build of the daemon, CLI wallet, RPC wallet and the two tools (~20 minutes);
- genesis tool: address prefix, round trip, `GENESIS_TX` regenerated and compared;
- difficulty simulation against the real `next_difficulty`;
- emission simulation (40 years, ends just under the 19,000,000 TEC cap);
- integration test (`tecnocoin/ci_test.py`, ~12 minutes): node from scratch and genesis
  accepted, founder balance and unlock, 100 mined blocks checked output by output, the
  premine listed by `get_transfers` at height 0, a 5 TEC spend proven to spend the genesis
  output, two-hop wallet transfers, exact 11-decimal change, main/sub/integrated addresses,
  ring size 16 with every decoy resolved on chain, two-node sync, and a three-node
  join/mine/leave/rejoin rehearsal.

Peers are all on 127.0.0.1, difficulty is fixed at 10, and mining uses one thread.

## Why CI mines with one thread (memory)

Raw evidence from the runs: with three daemons and two wallets on the runner, and two mining
threads each, `tecnocoind` logs `Exception: std::bad_alloc` from `[miner 0]` threads over and
over, plus `std::system_error`, and p2p connections drop
(`COMMAND_HANDSHAKE invoke failed. (-1, LEVIN_ERROR_CONNECTION)`). RandomX in fast mode
allocates a ~2 GB dataset per mining thread; the runner has 7 GB total, so the daemons run
out of memory. One mining thread made every check stable, and blocks still arrive instantly
at fixed difficulty 10.

Rule of thumb for real hardware: budget ~1 GB per idle daemon and ~2 GB extra per mining
thread with full-memory RandomX, plus the wallets.

## Loopback tests need --max-connections-per-ip

Monero accepts one incoming p2p connection per IP address by default
(`--max-connections-per-ip`, default 1, `src/p2p/net_node.cpp:179`). It is an anti-Sybil
default and it is enforced at accept time, before the handshake: the daemon logs
"CONNECTION FROM <ip> REFUSED, too many connections from the same address" and drops the
socket, which the other side sees as a handshake failure
("COMMAND_HANDSHAKE invoke failed. (-1, LEVIN_ERROR_CONNECTION)").

Because every node in the CI test is on 127.0.0.1, one node can only ever hold one incoming
loopback connection, and a second peer is refused. That looked like a p2p bug until the log
was read: it was this default. The test now passes `--max-connections-per-ip 16` to every
daemon. Any local multi-node rehearsal has to do the same; on real networks with distinct
IPs the default is correct and should stay.

## What a real rehearsal needs (not possible in CI)

1. Real difficulty, not `--fixed-difficulty 10`, with RandomX full memory enabled on all
   threads, run for days.
2. Several miners on separate machines joining and leaving repeatedly, so block propagation,
   orphan rate and reorgs are observed under real conditions.
3. Node restarts: clean shutdown and hard kill, then recovery, on a node that is not at the
   tip.
4. Wallet restore from seed with a restore height, and a fresh sync from scratch on a machine
   that has never seen the chain, then balance comparison against a known wallet.
5. Non-loopback networking: nodes on different hosts and networks, `--allow-local-ip` off,
   real peer discovery.
6. Evidence to keep: per-day height and top hash agreement across nodes, reorg events,
   orphan count, tx propagation latency, wallet restore balance match.

## What needs the founder's machine

Items 1-6 need hardware, real keys and time. The agent can prepare the scripts and the
checklist, but the multi-day soak, the real miners and the restore test have to run on
machines the founder controls.
