# TecnoCoin Desktop — wallet and miner

A small wallet for TecnoCoin (TEC) with a mining button. Everything runs on your PC: the wallet, the files and the mining. No account, no sign-up, nothing sent anywhere.

## What is in the folder

In the Windows package (`TecnoCoin-v20-windows.zip`):

- `TecnoCoin.exe` — the program (the interface opens in your browser).
- `bin\tecnocoind.exe` — the TecnoCoin node.
- `bin\tecnocoin-wallet-rpc.exe` — the wallet service.
- `bin\xmrig.exe` — the miner used for pool mining (see Third-party software below).
- `icon.ico` — the program icon, for a desktop shortcut.

In the Linux package (`TecnoCoin-v20-linux-x86_64.tar.gz`):

- `TecnoCoin` — the program (the interface opens in your browser).
- `start-TecnoCoin.sh` — starts the program with the libraries in `lib/`.
- `bin/tecnocoind`, `bin/tecnocoin-wallet-rpc`, `bin/xmrig` — the node, the wallet service and the miner.
- `lib/` — the libraries the bundled node and wallet service need.

## Requirements

- Windows 10 or 11, 64-bit, or Linux on a 64-bit PC (x86_64).
- A browser. The interface is a page in it.
- An internet connection, so the node can sync with the network.
- About 3 GB of free memory for full-speed mining. With less, the miner runs in a slower light mode instead of stopping.

## First run on Windows

1. Unpack the zip anywhere you can write, for example `D:\TecnoCoin` or a folder under `C:\Users\<you>`. Do not run it from inside the zip, and not in `C:\Program Files`: the program keeps its data next to itself and must be able to write there.
2. Double-click `TecnoCoin.exe`. The first time, Windows SmartScreen may warn you because the program is not code-signed: click **More info** and then **Run anyway**.
3. The browser opens `http://127.0.0.1:8899/` by itself. If it does not, open that address yourself.

## First run on Linux

1. Unpack the archive into a folder you can write to. It has no top folder of its own, so make one first:

   ```
   mkdir -p ~/tecnocoin
   cd ~/tecnocoin
   tar xzf ~/Downloads/TecnoCoin-v20-linux-x86_64.tar.gz
   ```

2. Start it:

   ```
   ./start-TecnoCoin.sh
   ```

3. The program prints `Interface ready at http://127.0.0.1:8899/` and opens your browser at that address. If the browser does not open, open the address yourself. Leave the terminal window open while you use the program; closing it stops everything.

Do not unpack into `/usr`, `/opt` or another folder you cannot write to: the program keeps its data next to itself.

## Create a wallet

1. In **Create a new wallet**, type a name, a password of 8 characters or more, and confirm it.
2. Click **Create the wallet**.
3. The **25 words** appear once only. They are the key to the money:
   - Write them on **paper**, in order, and keep the paper somewhere safe.
   - Never screenshot them, never send them to anyone, never store them in a photo or a notes app.
   - The program blocks copying and screenshots of that screen.
4. Tick the box and click **Done, continue**. The words are cleared from the page.

If you lose the words and keep the password you can still open the wallet on the same PC. If the PC or the files are lost and the words are gone, the money is gone.

## Address and balance

- **Address** is under the balance. It is what you mine to and what others send to. The **Copy** button copies it.
- **Balance** is the total, and **Available to spend** is what can actually be sent now.

## Mining on your own

1. Set **Threads**: leave one or two cores for the system. A 4-core PC gets 2, an 8-core PC gets 4.
2. Click **Start mining**. The node connects to the network and mines to the open wallet's address.
3. **Stop mining** stops the mining; the node keeps running.
4. A mined reward needs **60 confirmations** before it can be spent. Coins sent to you need 10 confirmations.

## Mining in the pool

The button under the mining card mines in the public TecnoCoin pool instead of on your own.

1. Open your wallet: the pool pays the address of the open wallet.
2. Click **Mine in the pool**. The program starts xmrig with that address as the login.
3. **Stop pool mining** ends it.

Pool and solo mining both use the CPU, so starting one stops the other.

The pool splits each block reward over its last 268 shares. It keeps the reward in its own wallet and sends it to your address when your balance reaches 0.5 TEC. There is no fee and no registration. The accepted and rejected counters show progress, not money: a share is not a payment. On a weak PC the speed is low and the first share can take a long time; that is normal. Pool mining also needs an internet connection to `tecnocoin.duckdns.org:3333`.

## Updating the program

The **Update** button at the bottom asks the TecnoCoin site for a newer version. If there is one, the program downloads it, checks its SHA-256 and its signature against the key built into the program, installs it and starts again. Nothing is installed if either check fails, and the program never updates itself in the background: it only does this when you press the button.

## Sending

Click **Send TEC**, enter the recipient address and the amount, and check both before confirming. A transfer cannot be undone.

## Restoring an older wallet

Click **Have the words of an older wallet? Restore it** under the cards, enter a new name, a new password and the 25 words in order, then **Restore the wallet**. A restore rereads the chain from the beginning, so it can take a while. If a wallet is already open, the program asks first and then closes it; its file stays where it is and nothing is deleted.

## Closing

- Click **Quit the program** at the bottom of the page. That stops the node and the wallet cleanly.
- Closing the browser tab or the window stops the miner at once. If you come back within 15 seconds the program keeps running, so reloading the page interrupts nothing.
- If the page stays closed, the program stops itself after about six minutes without the page.

## Where the files are

Everything lives in the `data` folder next to the program:

- `data/wallets/` (`data\wallets\` on Windows) — the wallet files (`.keys` and `.address`). Keep a backup on a USB stick.
- `data/node/` — the node data (the blockchain).
- `data/logs/` — run logs, useful when something goes wrong.

Never share the wallets folder or the password. Whoever has the files and the password can open the wallet.

## Privacy

- The interface listens on your PC only (`127.0.0.1`), not on the network.
- No telemetry, no accounts, no background update check.
- Outside connections: the node talking to network peers, xmrig talking to the pool when you start pool mining, and the Update button asking `tecnocoin.duckdns.org` for a new version when you press it.

## Common problems

- **"cannot create the data folder"**: the program is in a folder it cannot write to. Move the whole folder somewhere under your home folder and start it again.
- **"port 22581 is used by another program"**: another program holds the port. Close it (or a second copy of TecnoCoin) and start again.
- **The node stays on "starting", or says "not responding"**: check the internet connection, then restart the program. **Activity log** has the details.
- **Antivirus or SmartScreen blocks the file (Windows)**: add the program folder to its exclusions. The program is not code-signed, which is what makes Windows cautious.
- **Permission denied on Linux**: the files lost their executable bit, usually because the archive was unpacked by something that strips it. Run `chmod +x TecnoCoin start-TecnoCoin.sh bin/*` once.
- **Forgotten password**: there is no password recovery. The 25 words restore the money into a new wallet.

## Third-party software

- xmrig (`bin\xmrig.exe` on Windows, `bin/xmrig` on Linux) is [xmrig](https://github.com/xmrig/xmrig), the standard RandomX miner, licensed under GPL-3.0. It is unchanged; its source is at that address. It is used only for pool mining.

## Important

The network is new and early, running on a single seed node. There is no price, no market and no exchange.
