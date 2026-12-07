# TecnoCoin (TEC)

## Experimental test network - not a product

- This is an experimental test network. It can be reset, wiped or replaced at any time, and
  any balance on it can disappear with the reset. Do not put value on it, do not buy or sell
  it, and do not treat a balance as an investment.
- Premine, stated plainly: the genesis block pays 950,000 TEC to one founder address. That is
  5% of the 19,000,000 TEC cap, it is spendable after block 60, and it is the only premine.
  The remaining 18,050,000 TEC is mined, 100% of every block reward going to the miner, with
  no founder cut and no tail emission.
- There is no price, no market, no listing and no promise of value. Nothing here is an offer,
  a security, or a promise of profit, and no one should expect to make money from it.
- The software is provided as is, without warranty, under the BSD 3-clause licence.
- What the network is for: testing the chain, the wallets and the p2p code in public, with
  people who want to help find bugs. Bugs are expected. Report them; do not rely on it.


CryptoNote chain forked from Monero v0.18.5.1 (RandomX unmodified). Local isolated test network only, not launched.

- Cap 19,000,000 TEC, atomic unit 10^-11 (11 decimals), no tail emission.
- Genesis premine 950,000 TEC (5%) to the founder address (TEST address for now, replace before any launch).
- 18,050,000 TEC mined. 100% of every block reward goes to the miner. No founder cut.
- 30 second blocks, every hard fork up to v16 active from block 1.
- Addresses start with T. P2P 22580, RPC 22581, ZMQ 22582. No seed nodes.
- CI (`.github/workflows/build.yml`) builds, runs the genesis tool, difficulty and emission simulations and a node/wallet/mining/sync test.
- Launch consideration: ring size is 16, but until the chain has history there are fewer
  than 16 distinct decoys and upstream `wallet2` pads rings by repeating outputs, so
  early transactions have weaker privacy. See `SECURITY_REVIEW.md` item 5.
- Addresses are longer than Monero's: main and subaddresses are 97 characters (Monero: 95)
  and integrated addresses are 108 (Monero: 106), because the `T` prefix encodes to a longer
  base58 string. Any wallet, exchange or library that validates Monero's 95/106 character
  length will reject ours until it is updated. See `SECURITY_REVIEW.md` item 7.
- Licensing and naming: upstream Monero code is used under its BSD 3-clause licence and every
  upstream copyright notice is kept (`LICENSE`, `README.md`). The product is called TecnoCoin
  (TEC), not Monero; do not present it as Monero or as endorsed by the Monero Project.
- Rehearsal and launch planning: `REHEARSAL.md` (what CI covers, hardware a real rehearsal
  needs) and `LAUNCH_CRITERIA.md` (start conditions, seed nodes, checkpoints).
