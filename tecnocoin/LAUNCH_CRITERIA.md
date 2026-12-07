# Launch criteria (draft, for the founder to decide)

Nothing in this file has been executed. These are the conditions and decisions that must be
settled before a real launch, written so the gaps are visible rather than assumed.

## 1. Start difficulty and first blocks

- Genesis difficulty is 1 and the retarget uses the real `next_difficulty` with a 30 second
  target. `--fixed-difficulty` must not be used on a real network.
- With a handful of miners, the first few hundred blocks will swing widely in difficulty and
  orphans are expected. Decide whether to accept that or to start with a higher genesis
  difficulty.

## 2. Who mines first

- The founder should not be the only miner at the start, otherwise the founder mines a long
  private chain and every later miner joins a chain it did not participate in.
- Proposal: at least two independent miners ready before the start time, both synced to the
  same genesis hash.

## 3. Start time and published facts

- Announce one fixed UTC start time and publish, before it: the genesis hash, the first block
  hash, the release binary checksums, the seed node addresses, and the exact software
  version.
- Everyone must start from the same genesis hash. A mismatch means a different chain.

## 4. Seed nodes

- There are none today: `--add-exclusive-node` / `--add-peer` are manual.
- Proposal: at least three seed nodes on different hosts and networks, hardcoded in the
  release with a documented way to add more, plus a published list.

## 5. Checkpoints plan

- There are no checkpoints today, so a long reorg is possible if hashrate is low.
- Proposal: publish signed checkpoints after agreed block heights, treat them as advisory in
  the release notes, and state who signs them and how they are distributed. Checkpoints are a
  central control point and should be described as such.

## 6. Premine handling

- The premine is one output of 950,000 TEC, spendable after block 60.
- Because early rings duplicate decoys, a spend of that output is close to identifiable
  (see `SECURITY_REVIEW.md` items 5 and 8). Moving it early publishes the founder's
  transaction graph. Decide a policy before launch, not after.

## 7. Bridge

- The TEC/ETH bridge should not be enabled at launch. See the phase-2 repository README for
  the confirmation tiers, the reorg risk on a low-hashrate chain, and the operator key
  control point.

## 8. What must be published before launch

- Source for the exact release, reproducible build instructions, the licence and the fact that
  this is a Monero fork (BSD 3-clause notices kept), the audit status, the checkpoint policy,
  and the premine policy.
