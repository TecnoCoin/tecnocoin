# TecnoCoin on Windows

This package runs a node and a miner on a normal Windows PC. It joins the TecnoCoin network,
which runs on a single seed node. There is no price, no market and no listing, and the chain is
not scheduled for a reset.

## What you need

- Windows 10 or 11, 64-bit.
- About 4 GB of free disk, and at least 2 GB of free RAM if you mine.
- `tecnocoind.exe`, `tecnocoin-wallet-cli.exe` and these `.bat` files in one folder.

The Windows app package is published as release v15:
https://github.com/TecnoCoin/tecnocoin/releases/tag/v15 — it carries `TecnoCoin.exe` with the
node and the wallet service in `bin\`. This page describes the command-line layout instead: the
node, `tecnocoin-wallet-cli.exe` and the three `.bat` files, which the `windows` CI workflow
builds and does not publish as a download. To produce that layout, build it on Windows with
MSYS2 (`docs/testnet/WINDOWS_BUILD.md`), or run the Linux binaries inside WSL with the same
arguments.

## Quick start (3 steps)

1. Unzip the whole package into a folder, for example `C:\tec`.
2. The seed node `51.21.44.144:22580` is already set in `1-run-node.bat` (`SEED`). Change it
   only if a new seed address is announced.
3. Double-click `1-run-node.bat`. Leave the window open. The first sync can take a while.

## Mining (optional, for a weak PC)

1. Open `2-mine.bat` in Notepad, put your own address (starts with `T`) in `ADDRESS`. The seed is
   already set. Save.
2. Double-click `2-mine.bat`. It starts the node in a minimised window and asks the node to
   mine with one thread.

What to expect on a weak PC: one thread of RandomX is slow, the laptop gets warm and the fan
runs, and blocks may take a long time. Keep the machine plugged in. Mining is optional: a node
that only relays blocks is useful too.

## Wallet

`3-wallet.bat` opens a wallet named `mywallet` in this folder against your local node. To make
a new wallet, or to make the founder wallet offline, follow the numbered steps you were sent
for the founder keys; the rule is the same for every wallet: the 25 words and the password are
written on paper and never typed into a chat.

## Seed node note

The `.bat` files connect with `--add-peer 51.21.44.144:22580`. In this fork the `--seed-node`
option needs an address (`--seed-node ip:port`); the bare flag without an address crashes p2p
start-up, so do not use it.

## Files and folders

- `data\` is the blockchain. Deleting it means syncing from scratch again.
- `mywallet.keys` and `mywallet.address.txt` are your wallet. Back up the 25 words, not these.
- Logs are in `data\tecnocoin.log` (or the file named in the window).

## If something goes wrong

- "Firewall" prompt: allow it on private networks, otherwise peers cannot reach you.
- The node does not sync: check that the seed address in the `.bat` is right, and that your
  connection allows outgoing TCP to port 22580.
- "Address is not valid": the address must start with `T` and be 97 characters.
