# Founder keys and a new genesis (item 4, technical part)

The founder seed never leaves the founder's machine. We only ever take the public address.
The Arabic step-by-step for generating the wallet offline is in FOUNDER_KEYS_AR.txt.

## 1. Generate the wallet offline (the founder, on their own machine)

- Disconnect the network first, then run the wallet with `--offline` so it cannot talk to
  anything: `tecnocoin-wallet-cli --generate-new-wallet <path> --password <password> --offline`.
- The wallet prints the address (starts with `T`, 97 characters) and the 25 word seed once.
  The seed and the password go on paper and stay with the founder.
- What he sends us: the address string only. The address is public; it is safe in chat.

## 2. Put that address into the genesis (us, after the address arrives)

1. Run the genesis tool with the founder address. Its exact flags are listed by
   `tecnocoin-genesis-tool --help`, and the CI workflow (`.github/workflows/build.yml`) shows
   the invocation the build already uses; confirm the flag there before running it.
2. The tool prints the genesis transaction and the genesis hash. Update the founder address
   and the genesis transaction constants in the source. Done on 2026-12-04: the real founder
   public keys and the new `GENESIS_TX` are in the source. The earlier test keys with published
   secrets are not in this repository; if a copy of them turns up anywhere, treat it as burned.
3. Rebuild and push. CI fails if the checked-in `GENESIS_TX` does not match what the tool
   regenerates, so a wrong edit cannot pass silently.
4. Verify on the new chain, with raw output:
   - block 0 pays exactly 950,000 TEC (95000000000000000 atomic) in one output to the new
     address, unlock_time 60 (CI check 1b);
   - the premine is listed by `get_transfers {in:true}` at height 0. CI no longer checks this
     (check 4e is SKIPPED because the repo holds no founder seed), so do it by hand with the
     real founder wallet;
   - the founder wallet, restored from the seed on a clean machine with restore height 0,
     shows the same balance (do this once by hand, it is the real proof the seed is right).

## 3. Rules that do not change

- The seed and the password are never typed into chat, never photographed, never stored on a
  networked machine.
- A new founder address means a new genesis hash, so it is a new network: the old chain, the
  old genesis hash and every old test balance are dead. Say so in the release notes.
- The premine is one output and early rings duplicate decoys, so an early spend of it is
  traceable. Decide the premine policy before launch, not after (see LAUNCH_CRITERIA.md).
