# Reaching a home node with a playit.gg tunnel (read-only notes, no account created)

Why: a node at home has no public IP. A tunnel gives it a public address so other nodes can
connect to port 22580 (p2p). Only p2p needs to be public. RPC (22581) stays on 127.0.0.1.

What the playit.gg pages say (read on 2026-12-04, not tried):

1. Make a playit.gg account and install the playit agent on the PC that runs the node
   (download page: https://playit.gg/download/windows). On Linux the agent installs with
   apt and runs under systemd (`sudo systemctl enable --now playit`, then `playit setup`
   to claim it) - https://playit.gg/support/host-247-with-playit/
2. A game with no preset uses a custom tunnel of type TCP, TCP + UDP, or UDP. TecnoCoin p2p
   is TCP, local port 22580.
3. In the playit dashboard, create a TCP tunnel pointing at 127.0.0.1:22580. It gives a
   public address in the form host:port.
4. Put that address in the SEED line of windows\1-run-node.bat and windows\2-mine.bat on
   the other PCs (the part that says SEED_IP_HERE:22580), or give it to people as --add-peer.
5. The agent must stay running as long as the node should be reachable.

Things to know before relying on it:

- A playit staff reply in the forum (June 2026) says TCP tunnels now require Playit
  Premium. Price and current terms were not checked here; look at https://playit.gg before
  deciding. Source: https://discuss.playit.gg/t/simple-step-by-step-directions/5611
- The free tunnel address is shared infrastructure, can change, and has a small port
  limit (4 ports free, 16 with Premium). It is fine for a rehearsal, not for a permanent seed.
- The node's real IP is not exposed to peers, but all traffic passes through playit.
- Nodes behind the tunnel see peers' connections from playit's addresses, so per-IP limits
  (--max-connections-per-ip) apply to the tunnel as a whole.
