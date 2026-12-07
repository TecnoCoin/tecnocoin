# Public network launch: seed nodes, hosting, rehearsal (item 3)

Nothing here has been signed up for or purchased. Prices and terms were read on the
providers' own pages on 4 December 2026 and change often; confirm at checkout.

## Hard constraint found while checking: no mining on rented hosts

- Oracle Cloud acceptable use policy, section 1.3(d): customers may not "use the Services to
  perform cyber currency or crypto currency mining". Source:
  https://www.oracle.com/cloud/free/faq/ (AUP text quoted there) and the Oracle Cloud agreement.
- Hetzner terms and conditions, section 8.3: "The operation of applications for mining
  cryptocurrencies remains prohibited. These include, but are not limited to, mining, farming
  and plotting of cryptocurrencies." Source: https://www.hetzner.com/legal/terms-and-conditions/
- Consequence for the plan: rented VPSes run **nodes only** (relay and seed). Mining happens on
  the founder's own machine and on volunteers' own machines. Never start the miner on a VPS.

## Hosting options checked

| Option | What the provider page says | Card / signup | Mining allowed | Source |
| --- | --- | --- | --- | --- |
| Oracle Cloud Always Free | 2 AMD compute VMs at 1/8 OCPU and 1 GB each, plus Arm Ampere A1 with 12 GB of memory total (1,500 OCPU-hours and 9,000 GB-hours per month), 2 VCNs with public IPv4 | Card required: credit card or a debit card that works like credit. Prepaid, single-use and virtual cards are refused. A temporary authorisation hold is placed | No (AUP 1.3(d)) | https://www.oracle.com/cloud/free/ , https://www.oracle.com/cloud/free/faq/ |
| Hetzner Cloud | Entry cloud plans in the EUR 5.49 to 5.99 per month range excluding VAT (fragments on the page), locations Germany, Finland, USA, Singapore | Card or PayPal at signup | No (ToS 8.3) | https://www.hetzner.com/cloud/ , https://www.hetzner.com/legal/terms-and-conditions/ |
| Contabo VPS | Entry plan EUR 4.40 per month (list EUR 5.50), next tier EUR 6.00 per month (list EUR 7.50) | Card, PayPal or bank transfer | Not verified for Contabo; treat as node only | https://contabo.com/en/vps/ |
| DigitalOcean | The droplet pricing page as fetched lists 2 GiB / 2 vCPU / 60 GiB at USD 18.00 per month; the smallest droplets were not in the fetched text | Card or PayPal | Not verified; node only | https://www.digitalocean.com/pricing/droplets |
| Vultr | The pricing page as fetched shows hourly rates from USD 0.060 per hour upward; the small plans were not in the fetched text | Card or PayPal | Not verified; node only | https://www.vultr.com/pricing/ |

Recommendation: one Oracle Always Free instance as the primary seed (free, public IPv4) and one
small paid VPS (Hetzner or Contabo, about EUR 4 to 6 per month) as the second seed in a
different network and country. Arm A1 capacity in popular regions is often unavailable, so keep
the paid fallback. Both are nodes only.

Resource needs for our chain: a few hundred MB of disk now, 20 GB to be comfortable, about 1 GB
of RAM for the daemon (2 GB if it also serves many peers), one open TCP port.

## Setup steps for a seed node (Ubuntu 24.04, x86_64)

1. Create the instance with an SSH key, note the public IPv4.
2. Install build dependencies:
   `sudo apt-get update && sudo apt-get install -y build-essential cmake pkg-config libboost-all-dev libssl-dev libzmq3-dev libunbound-dev libsodium-dev libunwind8-dev liblzma-dev libreadline6-dev libexpat1-dev libpgm-dev libhidapi-dev libusb-1.0-0-dev libprotobuf-dev protobuf-compiler libudev-dev`
3. Get the source and build (1 to 2 vCPU takes 30 to 60 minutes):
   `git clone <repo> && cd tecnocoin && cmake -S . -B build -DCMAKE_BUILD_TYPE=Release && cmake --build build -j2`
4. Copy `build/bin/tecnocoind` to `/usr/local/bin/`.
5. Create the service user and data folder:
   `sudo useradd -r -m -d /var/lib/tecnocoin tecnocoin && sudo mkdir -p /var/lib/tecnocoin && sudo chown tecnocoin: /var/lib/tecnocoin`
6. Install the unit from `seed-node-setup.sh` (it writes `/etc/systemd/system/tecnocoind.service`).
7. Open the port: `sudo ufw allow 22580/tcp`, and the same rule in the cloud provider's security
   list. RPC stays on 127.0.0.1 and is never exposed.
8. Start it: `sudo systemctl enable --now tecnocoind`, then `journalctl -u tecnocoind -f`.
9. Publish the address as `IP:22580` and check from another machine:
   `tecnocoind --data-dir /tmp/t --add-exclusive-node IP:22580 --p2p-bind-port 22680 --rpc-bind-port 22681 --zmq-rpc-bind-port 22682 --non-interactive`
   then `curl -s -X POST http://127.0.0.1:22681/get_info | head -c 400` and confirm the height
   matches the seed.

Important flags for a seed: do **not** pass `--hide-my-port` (the seed has to accept incoming
peers), do **not** pass `--add-exclusive-node` (that would stop it talking to anyone else), keep
`--max-connections-per-ip` at its default 1, and do not enable mining.

## 24 to 48 hour rehearsal plan

Phase 0, first hour
- Both seeds up on the new genesis, same top hash. The founder's home node connects to seed 1.
- Record: genesis hash, first block hash, binary checksums, seed IPs, start time.

Phase 1, hours 1 to 12
- The founder mines from home with 1 to 2 threads. Every hour record height and top hash on each node,
  peer counts, and any reorg (a top hash change at the same height).
- Restart seed 1 once (clean stop) and `kill -9` seed 2 once; both must recover and resync.

Phase 2, hours 12 to 36
- A volunteer joins from a different network with the Windows package and mines for a while.
- Stop the home miner for an hour and confirm the chain stalls rather than corrupts, then resume.
- Watch propagation: time from a block found on one node to it appearing on the other.

Phase 3, hours 36 to 48
- Restore the founder wallet from its 25 words on a clean machine with restore height 0, rescan,
  and compare the balance with the original wallet. This is the real proof the seed works.
- Fresh sync from scratch on a new instance and record how long it takes.

Evidence to keep for the report: per-hour height and hash table, reorg events, sync times,
restore balance match, and any crash with its log excerpt.

Chain rule: the chain is not scheduled for a reset. If consensus looks wrong, diagnose it and
fix forward on the same chain; starting a new chain would discard every balance mined so far.

## What needs the founder

- An Oracle Cloud account (card required) and/or a paid VPS, and the choice between them.
- His own machine mining for the rehearsal, and the decision on the start time.
- A legal read on publishing a coin at all, before anything is announced.
