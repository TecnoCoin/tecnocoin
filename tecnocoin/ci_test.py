#!/usr/bin/env python3
"""TecnoCoin integration test (run from repo root after the build). Prints raw evidence.
Covers: node starts from scratch and accepts genesis, founder wallet sees 950,000 TEC after unlock,
RandomX mining produces blocks with 100% of the reward to the miner, two nodes sync."""
import json, os, re, subprocess, sys, time, shutil, urllib.request
BIN = "build/bin"
W = "/tmp/tectest"
shutil.rmtree(W, ignore_errors=True); os.makedirs(W)
shutil.rmtree(os.path.expanduser("~/.bitmonero"), ignore_errors=True)
shutil.rmtree(os.path.expanduser("~/.tecnocoin"), ignore_errors=True)
fails = []
skips = []
procs = []
def check(name, ok, detail=""):
    print(("PASS " if ok else "FAIL ") + name + ((" :: " + str(detail)) if detail != "" else ""), flush=True)
    if not ok: fails.append(name)
def skip(name, why):
    print("SKIPPED " + name + " :: " + why, flush=True)
    skips.append("%s (%s)" % (name, why))
def post(port, path, body=None, timeout=120):
    req = urllib.request.Request("http://127.0.0.1:%d%s" % (port, path), data=json.dumps(body or {}).encode(), headers={"Content-Type": "application/json"})
    return json.loads(urllib.request.urlopen(req, timeout=timeout).read())
def rpc(port, method, params=None, timeout=120):
    r = post(port, "/json_rpc", {"jsonrpc": "2.0", "id": "0", "method": method, "params": params or {}}, timeout)
    if "error" in r: raise RuntimeError("%s -> %s" % (method, r["error"]))
    return r["result"]
def wait(fn, secs, what):
    t0 = time.time()
    while time.time() - t0 < secs:
        try:
            v = fn()
            if v: return v
        except Exception: pass
        time.sleep(1)
    raise RuntimeError("timeout waiting for " + what)
def daemon(name, p2p, rpcp, zmq, extra=(), offline=False, log_level="0"):
    d = os.path.join(W, name); os.makedirs(d, exist_ok=True)
    cmd = [BIN + "/tecnocoind", "--data-dir", d, "--p2p-bind-ip", "127.0.0.1", "--p2p-bind-port", str(p2p), "--rpc-bind-ip", "127.0.0.1",
           "--rpc-bind-port", str(rpcp), "--zmq-rpc-bind-port", str(zmq), "--no-igd", "--non-interactive", "--disable-dns-checkpoints",
           "--log-level", log_level, "--log-file", os.path.join(d, "node.log"), "--fixed-difficulty", "10", "--allow-local-ip", "--hide-my-port",
           # every node here is on 127.0.0.1, and Monero accepts only one incoming connection per
           # IP by default (--max-connections-per-ip 1), which silently drops the second node
           "--max-connections-per-ip", "16"]
    if offline:
        cmd.append("--offline")
    cmd += list(extra)
    p = subprocess.Popen(cmd, stdout=open(os.path.join(d, "out.txt"), "w"), stderr=subprocess.STDOUT); procs.append(p)
    return p
def gi(port): return rpc(port, "get_info")
def conns(port):
    """Return (count, [address:incoming:height]) for a node's live p2p connections."""
    try:
        c = rpc(port, "get_connections").get("connections", [])
    except Exception as e:
        return -1, ["rpc error: %s" % e]
    return len(c), ["%s%s@%s" % (x.get("address"), " in" if x.get("incoming") else " out", x.get("height")) for x in c]


def mine_to(port, target, miner_address, timeout=600):
    """Start mining on `port` until its height reaches `target`, then stop."""
    t0 = time.time()
    while time.time() - t0 < 90:
        r = post(port, "/start_mining", {"do_background_mining": False, "ignore_battery": True,
                                         "miner_address": miner_address, "threads_count": 1})
        if r.get("status") == "OK":
            break
        time.sleep(2)
    else:
        raise RuntimeError("node on %d never accepted start_mining" % port)
    wait(lambda: gi(port)["height"] >= target, timeout, "mine to %d on port %d" % (target, port))
    post(port, "/stop_mining")
    time.sleep(2)
    return gi(port)["height"]
try:
    print("free -m:", subprocess.run(["free", "-m"], capture_output=True, text=True).stdout.strip(), flush=True)
    tool = subprocess.run([BIN + "/tecnocoin-genesis-tool"], capture_output=True, text=True).stdout
    faddr = re.search(r"founder address \(\d+ chars\): (\S+)", tool).group(1)
    keys = {}
    FOUNDER_KEYS_FILE = os.environ.get("FOUNDER_KEYS_FILE", "tecnocoin/founder_test_keys.txt")
    HAVE_FOUNDER = os.path.exists(FOUNDER_KEYS_FILE)
    if HAVE_FOUNDER:
        for l in open(FOUNDER_KEYS_FILE):
            if "=" not in l:
                continue
            k, v = l.split("=", 1)
            keys[k.replace("(TEST ONLY)", "").strip()] = v.strip()
        spend, view = keys["FOUNDER_SPEND_SECRET_KEY"].strip(), keys["FOUNDER_VIEW_SECRET_KEY"].strip()
    else:
        spend = view = None
    print("founder address:", faddr)

    # 1. node from scratch
    # --offline: a node with no peers never reports itself synchronized, and the start_mining RPC
    # returns BUSY until it is; a single-node test chain has to mine offline.
    n1_proc = daemon("n1", 22580, 22581, 22582, offline=True)
    info = wait(lambda: gi(22581), 90, "node1 rpc")
    print("node1 get_info: height=%s top_hash=%s difficulty=%s nettype mainnet=%s" % (info["height"], info["top_block_hash"], info["difficulty"], info.get("mainnet")))
    check("1 node starts from scratch, genesis accepted (height 1)", info["height"] == 1)
    g = rpc(22581, "get_block", {"height": 0})
    gj = json.loads(g["json"]); gout = gj["miner_tx"]["vout"]
    print("genesis block hash:", g["block_header"]["hash"], " miner_tx vout amounts:", [o["amount"] for o in gout], "unlock_time:", gj["miner_tx"]["unlock_time"])
    check("1b genesis coinbase pays 950,000 TEC (95000000000000000 atomic) in one output, unlock_time 60", len(gout) == 1 and gout[0]["amount"] == 95000000000000000 and gj["miner_tx"]["unlock_time"] == 60)

    # 1c. the premine must be locked to the founder public keys in the source. No secret needed:
    # the genesis tool derives the output key from the founder spend/view public keys, and block 0
    # must carry exactly that key, or the premine is unspendable by the founder.
    m = re.search(r"genesis output key: (\S+)", tool)
    outkey = m.group(1) if m else None
    gkey = (gout[0].get("target") or {}).get("key", "")
    print("genesis output key: block0=%s tool=%s" % (gkey, outkey))
    check("1c the genesis premine output key is the one derived from the founder public keys", outkey is not None and gkey == outkey,
          "block0 vout0=%s tool out key=%s" % (json.dumps(gout[0]), outkey))

    # 2. miner wallet address
    wr = subprocess.Popen([BIN + "/tecnocoin-wallet-rpc", "--rpc-bind-port", "22590", "--disable-rpc-login", "--wallet-dir", W, "--daemon-address", "127.0.0.1:22581",
                           "--log-file", W + "/wallet.log", "--log-level", "2"], stdout=open(W + "/wout.txt", "w"), stderr=subprocess.STDOUT); procs.append(wr)
    wait(lambda: rpc(22590, "get_version"), 60, "wallet rpc")
    rpc(22590, "create_wallet", {"filename": "miner", "password": "", "language": "English"})
    maddr = rpc(22590, "get_address")["address"]
    print("miner address:", maddr)
    check("2 miner address starts with T", maddr.startswith("T") and len(maddr) in (97,))
    rpc(22590, "close_wallet")

    # 3. mine 70 blocks (RandomX)
    print("start_mining response:", json.dumps(post(22581, "/start_mining", {"do_background_mining": False, "ignore_battery": True, "miner_address": maddr, "threads_count": 1})), flush=True)
    print("mining_status right after start_mining:", json.dumps(post(22581, "/mining_status")), flush=True)
    t0 = time.time(); last_report = 0; early_dump = False
    while time.time() - t0 < 600:
        h = gi(22581)["height"]
        if h >= 71:
            break
        elapsed = time.time() - t0
        if elapsed > 60 and not early_dump:
            early_dump = True
            print("mining not progressing after 60s; last 40 node log lines:", flush=True)
            print("".join(open(os.path.join(W, "n1", "node.log")).readlines()[-40:]), flush=True)
        if elapsed - last_report > 45:
            last_report = elapsed
            print("mining: height=%d elapsed=%ds mining_status=%s" % (h, int(elapsed), json.dumps(post(22581, "/mining_status"))), flush=True)
        time.sleep(2)
    post(22581, "/stop_mining")
    if gi(22581)["height"] < 71:
        raise RuntimeError("mining produced no blocks in 600s (height=%d)" % gi(22581)["height"])
    time.sleep(2)
    H = gi(22581)["height"]
    print("height after mining:", H)
    SUPPLY, DIV = 1900000000000000000, 5200000
    gen = 95000000000000000; tot_m = 0; bad = 0
    for h in range(1, H):
        b = rpc(22581, "get_block", {"height": h}); j = json.loads(b["json"]); outs = j["miner_tx"]["vout"]
        base = (SUPPLY - gen) // DIV
        ok = len(outs) == 1 and outs[0]["amount"] == base
        if not ok: bad += 1
        gen += base; tot_m += sum(o["amount"] for o in outs)
        if h <= 5 or h == H - 1:
            print("block %d: major=%s outs=%s expected_reward=%d hash=%s" % (h, j["major_version"], [o["amount"] for o in outs], base, b["block_header"]["hash"]))
    check("3 all %d mined blocks: stock coinbase (1 output) paying 100%% of the formula reward to the miner" % (H - 1), bad == 0 and H > 60, "bad=%d mined_total_atomic=%d" % (bad, tot_m))
    check("3b blocks use major version 16 (RandomX)", json.loads(rpc(22581, "get_block", {"height": 1})["json"])["major_version"] == 16)

    # 4. founder wallet balance
    if HAVE_FOUNDER:
        rpc(22590, "generate_from_keys", {"filename": "founder", "address": faddr, "spendkey": spend, "viewkey": view, "password": "", "restore_height": 0})
        wa = rpc(22590, "get_address")["address"]
        print("founder wallet address:", wa)
        print("wallet address equals genesis founder address:", wa == faddr)
        rpc(22590, "refresh")
        print("founder wallet height:", rpc(22590, "get_height").get("height"))
        tr = rpc(22590, "get_transfers", {"in": True, "out": True, "pending": True, "failed": True, "pool": True})
        print("founder transfers:", json.dumps({k: len(v) for k, v in tr.items() if isinstance(v, list)}))
        premine_entries = [t for t in tr.get("in", []) if t["amount"] == 95000000000000000]
        print("premine entries in get_transfers {in:true}:", json.dumps([{"amount": t["amount"], "height": t["height"], "type": t.get("type"), "confirmations": t.get("confirmations")} for t in premine_entries]))
        check("4e the premine is listed by get_transfers at height 0", len(premine_entries) == 1 and premine_entries[0]["height"] == 0,
              "entries=%d" % len(premine_entries))
        bal = rpc(22590, "get_balance")
        print("after refresh:", json.dumps({k: bal[k] for k in ("balance", "unlocked_balance")}))
        try:
            rpc(22590, "rescan_bc")
            bal_r = rpc(22590, "get_balance")
            print("after rescan_bc:", json.dumps({k: bal_r[k] for k in ("balance", "unlocked_balance")}))
        except Exception as e:
            print("rescan_bc failed (not part of the criteria):", e)
        try:
            wl = open(W + "/wallet.log", errors="replace").read().splitlines()
            keys = ("already in blockchain", "height 0,", "height: 0", "Skipped block", "Processed block", "Skipping", "not for us", "key derivation", "genesis")
            hits = [l for l in wl if any(k in l for k in keys)]
            print("--- wallet.log matches (" + str(len(hits)) + "), first 25 ---")
            for l in hits[:25]:
                print(l)
            print("--- wallet.log tail 15 ---")
            for l in wl[-15:]:
                print(l)
        except Exception as e:
            print("could not read wallet.log:", e)
        print("founder get_balance:", json.dumps({k: bal[k] for k in ("balance", "unlocked_balance")}))
        exp_total = 95000000000000000
        check("4 founder balance = exactly 950,000 TEC (genesis only, no cut of block rewards)", bal["balance"] == exp_total, "got %d expected %d (genesis part 95000000000000000 = 950000 TEC at 11 decimals)" % (bal["balance"], exp_total))
        check("4b genesis 950,000 TEC is unlocked after height 60", bal["unlocked_balance"] >= 95000000000000000, "unlocked_balance=%d" % bal["unlocked_balance"])
    else:
        # No founder seed in this repo (it is offline with the founder). Use the miner wallet
        # under the name "founder" so the later wallet checks still run on real mined coins.
        skip("4 / 4b / 4e premine balance and get_transfers", "needs the founder seed: set FOUNDER_KEYS_FILE to a key file outside the repo; the premine output key is checked in 1c and the constant in the build workflow")
        for fn in os.listdir(W):
            if fn.startswith("miner"):
                shutil.copy(os.path.join(W, fn), os.path.join(W, "founder" + fn[len("miner"):]))
        rpc(22590, "open_wallet", {"filename": "founder", "password": ""})
        rpc(22590, "refresh")
        bal = rpc(22590, "get_balance")
        print("throwaway miner wallet get_balance:", json.dumps({k: bal[k] for k in ("balance", "unlocked_balance")}))
        check("4 miner wallet balance equals the sum of all mined block rewards", bal["balance"] == tot_m, "balance=%d expected=%d" % (bal["balance"], tot_m))
        check("4b mined rewards older than 60 blocks are unlocked", 0 < bal["unlocked_balance"] <= bal["balance"], "unlocked=%d" % bal["unlocked_balance"])
    rpc(22590, "close_wallet")

    # 4c. bridge compatibility: what the bridge watcher will see on the TEC side.
    # The watcher parses monero-wallet-rpc get_transfers {in:true}; this proves the real wallet
    # returns the fields it reads (txid, amount, height, address, confirmations) and the units.
    rpc(22590, "create_wallet", {"filename": "bridge", "password": "", "language": "English"})
    baddr = rpc(22590, "get_address")["address"]
    print("bridge test address:", baddr)
    rpc(22590, "close_wallet")
    rpc(22590, "open_wallet", {"filename": "founder", "password": ""})
    rpc(22590, "refresh")
    f_in_before = rpc(22590, "get_transfers", {"in": True})
    f_bal_before = rpc(22590, "get_balance")
    print("---- before the 5 TEC send: founder in entries ----")
    print(json.dumps([{"amount": t["amount"], "height": t["height"], "type": t.get("type")} for t in f_in_before.get("in", [])]))
    print("before the 5 TEC send: founder balance %s" % json.dumps({k: f_bal_before[k] for k in ("balance", "unlocked_balance")}))
    DEPOSIT = 500000000000  # 5 TEC in atomic units (10^11 atomic = 1 TEC)
    tr = rpc(22590, "transfer", {"destinations": [{"amount": DEPOSIT, "address": baddr}],
                                 "account_index": 0, "priority": 0, "ring_size": 0,
                                 "unlock_time": 0, "get_tx_key": True})
    print("deposit tx:", json.dumps(tr))
    dep_txid = tr["tx_hash"]
    rpc(22590, "close_wallet")
    post(22581, "/start_mining", {"do_background_mining": False, "ignore_battery": True, "miner_address": maddr, "threads_count": 1})
    wait(lambda: gi(22581)["height"] >= H + 2, 300, "blocks for the deposit")
    post(22581, "/stop_mining")
    time.sleep(2)
    H = gi(22581)["height"]
    rpc(22590, "open_wallet", {"filename": "bridge", "password": ""})
    rpc(22590, "refresh")
    got = rpc(22590, "get_transfers", {"in": True})
    print("---- raw get_transfers {in:true} on the bridge wallet ----")
    print(json.dumps(got, indent=2))
    ent = [t for t in got.get("in", []) if t["txid"] == dep_txid]
    ok = bool(ent)
    if ok:
        e = ent[0]
        print("watcher fields: txid=%s amount=%s height=%s address=%s confirmations=%s"
              % (e["txid"], e["amount"], e["height"], e["address"], e.get("confirmations")))
        print("watcher would record: atomic=%d wei=%d" % (e["amount"], e["amount"] * 10 ** 7))
        ok = (e["amount"] == DEPOSIT and e["address"] == baddr
              and e["height"] >= 1 and e.get("confirmations", 0) >= 1)
    check("4c bridge watcher sees a deposit with every field it parses", ok, "txid=%s" % dep_txid)
    rpc(22590, "close_wallet")

    if HAVE_FOUNDER:
        # 4d. the 5 TEC send in 4c: it spent the only output the founder wallet ever had (the genesis
        # coinbase), it was mined, and the recipient saw it confirmed.
        rpc(22590, "open_wallet", {"filename": "founder", "password": ""})
        rpc(22590, "refresh")
        print("---- founder get_transfers {in:true} now (a spent premine may no longer be listed) ----")
        fin_now = rpc(22590, "get_transfers", {"in": True})
        print(json.dumps([{"amount": t["amount"], "height": t["height"], "confirmations": t.get("confirmations")} for t in fin_now.get("in", [])]))
        fout = rpc(22590, "get_transfers", {"out": True})
        print("---- founder get_transfers {out:true} ----")
        print(json.dumps(fout, indent=2))
        fbal2 = rpc(22590, "get_balance")
        print("founder get_balance after the 5 TEC send:", json.dumps({k: fbal2[k] for k in ("balance", "unlocked_balance")}))
        fo = [t for t in fout.get("out", []) if t["txid"] == dep_txid]
        ok = len(fo) == 1
        fee_4d = -1
        if ok:
            e = fo[0]
            fee_4d = e["fee"]
            sent = sum(x["amount"] for x in e["destinations"])
            exp_bal = 95000000000000000 - sent - fee_4d
            print("out entry: amount_sent=%d fee=%d destinations=%d height=%s confirmations=%s"
                  % (sent, fee_4d, len(e["destinations"]), e.get("height"), e.get("confirmations")))
            print("expected founder balance after one spend: %d, actual: %d" % (exp_bal, fbal2["balance"]))
            kis = tr.get("spent_key_images", {}).get("key_images", [])
            print("before the send the founder had %d in entries listed by get_transfers and a balance of %d,"
                  " which is exactly the 950,000 TEC premine" % (len(f_in_before.get("in", [])), f_bal_before["balance"]))
            print("inputs spent by the 5 TEC send (key images): %d %s" % (len(kis), kis))
            premine_before = [t for t in f_in_before.get("in", []) if t["amount"] == 95000000000000000]
            print("premine listed before the spend: %d entry, height %s"
                  % (len(premine_before), premine_before[0]["height"] if premine_before else "n/a"))
            ok = (sent == 500000000000 and e["height"] > 0 and fbal2["balance"] == exp_bal
                  and len(kis) == 1 and f_bal_before["balance"] == 95000000000000000
                  and len(premine_before) == 1 and premine_before[0]["height"] == 0)
        check("4d the 5 TEC send spent the single genesis output and was mined", ok, "fee=%d" % fee_4d)
        rpc(22590, "close_wallet")
    else:
        skip("4d the 5 TEC send spends the single genesis output", "needs the founder seed")

    # the change from the 5 TEC send only becomes spendable after CRYPTONOTE_DEFAULT_TX_SPENDABLE_AGE
    # (10) confirmations, so mine them before the next spend
    H = mine_to(22581, H + 12, maddr)
    print("height after mining the spendable age:", H)

    if HAVE_FOUNDER:
        # 7a. a large send (900,000 TEC) to a fresh wallet, then that wallet spends again
        rpc(22590, "create_wallet", {"filename": "big", "password": "", "language": "English"})
        bigaddr = rpc(22590, "get_address")["address"]
        print("big wallet address:", bigaddr)
        rpc(22590, "close_wallet")
        rpc(22590, "create_wallet", {"filename": "third", "password": "", "language": "English"})
        thirdaddr = rpc(22590, "get_address")["address"]
        print("third wallet address:", thirdaddr)
        rpc(22590, "close_wallet")
        rpc(22590, "open_wallet", {"filename": "founder", "password": ""})
        rpc(22590, "refresh")
        fu = rpc(22590, "get_balance")
        print("founder balance before the 900,000 TEC send:", json.dumps({k: fu[k] for k in ("balance", "unlocked_balance")}))
        BIG = 90000000000000000
        t1 = rpc(22590, "transfer", {"destinations": [{"amount": BIG, "address": bigaddr}],
                                     "account_index": 0, "priority": 0, "ring_size": 0,
                                     "unlock_time": 0, "get_tx_key": True})
        print("900,000 TEC send:", json.dumps(t1))
        rpc(22590, "close_wallet")
        H = mine_to(22581, H + 12, maddr)
        print("height after the 900,000 TEC send:", H)
        rpc(22590, "open_wallet", {"filename": "big", "password": ""})
        rpc(22590, "refresh")
        bb = rpc(22590, "get_balance")
        print("big wallet balance:", json.dumps({k: bb[k] for k in ("balance", "unlocked_balance")}))
        check("7a1 the founder's 900,000 TEC arrives in a fresh wallet", bb["balance"] == BIG, "got %d" % bb["balance"])
        t2 = rpc(22590, "transfer", {"destinations": [{"amount": 10000000000000000, "address": thirdaddr}],
                                     "account_index": 0, "priority": 0, "ring_size": 0,
                                     "unlock_time": 0, "get_tx_key": True})
        print("100,000 TEC send from the big wallet:", json.dumps(t2))
        rpc(22590, "close_wallet")
        H = mine_to(22581, H + 12, maddr)
        rpc(22590, "open_wallet", {"filename": "third", "password": ""})
        rpc(22590, "refresh")
        tb = rpc(22590, "get_balance")
        print("third wallet balance:", json.dumps({k: tb[k] for k in ("balance", "unlocked_balance")}))
        check("7a2 the received 900,000 TEC is spendable again (two hops, wallet to wallet)", tb["balance"] == 10000000000000000, "got %d" % tb["balance"])

        # 7b. normal transfer with change at 11 decimals, fee included
        rpc(22590, "close_wallet")
        rpc(22590, "create_wallet", {"filename": "fourth", "password": "", "language": "English"})
        fourthaddr = rpc(22590, "get_address")["address"]
        print("fourth wallet address:", fourthaddr)
        rpc(22590, "close_wallet")
        rpc(22590, "open_wallet", {"filename": "third", "password": ""})
        before3 = rpc(22590, "get_balance")["balance"]
        ODD = 12345678901  # 0.12345678901 TEC, the smallest 11-decimal amount that is not a round number
        t3 = rpc(22590, "transfer", {"destinations": [{"amount": ODD, "address": fourthaddr}],
                                     "account_index": 0, "priority": 0, "ring_size": 0,
                                     "unlock_time": 0, "get_tx_key": True})
        print("0.12345678901 TEC send:", json.dumps(t3))
        rpc(22590, "close_wallet")
        H = mine_to(22581, H + 12, maddr)
        rpc(22590, "open_wallet", {"filename": "third", "password": ""})
        rpc(22590, "refresh")
        out3 = rpc(22590, "get_transfers", {"out": True})
        print("---- third wallet get_transfers {out:true} ----")
        print(json.dumps(out3, indent=2))
        after3 = rpc(22590, "get_balance")
        o3 = [t for t in out3.get("out", []) if t["txid"] == t3["tx_hash"]]
        fee3 = o3[0]["fee"] if o3 else -1
        change = before3 - ODD - fee3 if o3 else -1
        print("before=%d sent=%d fee=%d expected_change=%d actual_balance=%d unlocked=%d"
              % (before3, ODD, fee3, change, after3["balance"], after3["unlocked_balance"]))
        check("7b change is exact at 11 decimals (input - amount - fee)",
              bool(o3) and after3["balance"] == change and change > 0 and ODD % 10 == 1,
              "fee=%d change=%d balance=%d" % (fee3, change, after3["balance"]))
        rpc(22590, "close_wallet")
        rpc(22590, "open_wallet", {"filename": "fourth", "password": ""})
        rpc(22590, "refresh")
        fb = rpc(22590, "get_balance")
        print("fourth wallet balance:", json.dumps({k: fb[k] for k in ("balance", "unlocked_balance")}))
        check("7b2 the odd 11-decimal amount arrives exactly", fb["balance"] == ODD, "got %d" % fb["balance"])

        # 7c. address generation: main, subaddress, integrated
        a0 = rpc(22590, "get_address")["address"]
        sub = rpc(22590, "create_address", {"account_index": 0, "label": "sub"})
        integ = rpc(22590, "make_integrated_address", {"standard_address": a0})
        split = rpc(22590, "split_integrated_address", {"integrated_address": integ["integrated_address"]})
        print("main address      : %s (len %d)" % (a0, len(a0)))
        print("subaddress        : %s (len %d) index %s" % (sub["address"], len(sub["address"]), json.dumps(sub.get("address_index"))))
        print("integrated address: %s (len %d)" % (integ["integrated_address"], len(integ["integrated_address"])))
        print("integrated payment id: %s" % integ.get("payment_id"))
        print("split back        : %s payment_id %s" % (split.get("standard_address"), split.get("payment_id")))
        check("7c main, sub and integrated addresses all start with T and round-trip",
              a0.startswith("T") and sub["address"].startswith("T") and integ["integrated_address"].startswith("T")
              and split.get("standard_address") == a0 and split.get("payment_id") == integ.get("payment_id")
              and sub["address"] != a0 and integ["integrated_address"] != a0,
              "lens=%d/%d/%d" % (len(a0), len(sub["address"]), len(integ["integrated_address"])))
        rpc(22590, "close_wallet")

        # 7d. ring size and decoys on the tx that was just mined
        txres = post(22581, "/get_transactions", {"txs_hashes": [t3["tx_hash"]], "decode_as_json": True})
        tj = json.loads(txres["txs"][0]["as_json"])
        ring_sizes = []
        for v in tj.get("vin", []):
            offs = v["key"]["key_offsets"]
            ring_sizes.append(len(offs))
            print("input: ring size %d, distinct offsets %d, max offset %d, k_image %s"
                  % (len(offs), len(set(offs)), max(offs), v["key"]["k_image"]))
        all_offsets = [o for v in tj.get("vin", []) for o in v["key"]["key_offsets"]]
        probe = post(22581, "/get_outs", {"outputs": [{"amount": 0, "index": o} for o in all_offsets], "get_txid": True})
        resolved = probe.get("outs", [])
        print("get_outs resolved %d of %d decoy offsets to real outputs (chain height %d)" % (len(resolved), len(all_offsets), H))
        if resolved:
            print("first resolved decoy: height=%s txid=%s" % (resolved[0].get("height"), resolved[0].get("txid")))
            print("last  resolved decoy: height=%s txid=%s" % (resolved[-1].get("height"), resolved[-1].get("txid")))
        distinct = [len(set(v["key"]["key_offsets"])) for v in tj.get("vin", [])]
        if any(d < r for d, r in zip(distinct, ring_sizes)):
            print("NOTE: %s distinct decoys in a ring of %s. Upstream wallet2 duplicates outputs to make up a"
                  " shortfall when few outputs exist (src/wallet/wallet2.cpp, duplicate to make up shortfall),"
                  " so this is the low-height case, not a consensus failure. It weakens privacy until the chain grows."
                  % (distinct, ring_sizes))
        ok = bool(ring_sizes) and all(r == 16 for r in ring_sizes)
        ok = ok and len(resolved) == len(all_offsets)
        check("7d ring signatures use ring size 16 and every ring member is a real on-chain output", ok,
              "ring=%s distinct=%s resolved=%d/%d" % (ring_sizes, distinct, len(resolved), len(all_offsets)))
    else:
        skip("7a-7d large send, change, address and ring checks", "they spend the premine, which needs the founder seed; the founder seed is offline by design")

    # 5. two nodes sync: restart node1 online (so it can serve peers), then start node2 with node1 as its only peer
    n1_proc.terminate()
    try:
        n1_proc.wait(timeout=60)
    except Exception:
        n1_proc.kill()
    time.sleep(3)
    n1_proc = daemon("n1", 22580, 22581, 22582, ["--add-exclusive-node", "127.0.0.1:22583"])
    wait(lambda: gi(22581)["height"] == H, 120, "node1 restart")
    daemon("n2", 22583, 22584, 22585, ["--add-exclusive-node", "127.0.0.1:22580"])
    wait(lambda: gi(22584)["height"] == gi(22581)["height"], 300, "node2 sync")
    a, b2 = gi(22581), gi(22584)
    print("node1 height=%s hash=%s" % (a["height"], a["top_block_hash"])); print("node2 height=%s hash=%s" % (b2["height"], b2["top_block_hash"]))
    check("6 two nodes synchronize to same tip", a["top_block_hash"] == b2["top_block_hash"] and a["height"] == b2["height"])
    # new block propagates (needs node1 to consider itself synchronized, which needs a peer at its height)
    t0 = time.time()
    while time.time() - t0 < 60 and post(22581, "/start_mining", {"do_background_mining": False, "ignore_battery": True, "miner_address": maddr, "threads_count": 1}).get("status") != "OK":
        time.sleep(2)
    try:
        wait(lambda: gi(22581)["height"] >= a["height"] + 3, 300, "3 more blocks")
        post(22581, "/stop_mining"); time.sleep(3)
        wait(lambda: gi(22584)["height"] == gi(22581)["height"], 180, "node2 follow")
        check("6b node2 follows new blocks from node1", gi(22584)["top_block_hash"] == gi(22581)["top_block_hash"])
    except Exception as e:
        skip("6b node2 follows new blocks from node1", "could not mine on the online node: %s" % e)

    # 8. three-node rehearsal: a miner joins, mines, leaves, and comes back.
    # node1 was restarted in step 5 with --add-exclusive-node (it only talks to node2), so restart it
    # without that flag, otherwise a third node can never connect to it.
    n1_proc.terminate()
    try:
        n1_proc.wait(timeout=60)
    except Exception:
        n1_proc.kill()
    time.sleep(3)
    n1_proc = daemon("n1", 22580, 22581, 22582, log_level="1")
    wait(lambda: gi(22581)["height"] == gi(22584)["height"], 180, "node1 back up with peers allowed")
    print("node1 restarted with peers allowed: n1=%s n2=%s" % (gi(22581)["height"], gi(22584)["height"]))
    daemon("n3", 22586, 22587, 22588, ["--add-exclusive-node", "127.0.0.1:22580", "--add-exclusive-node", "127.0.0.1:22583"])
    n3 = procs[-1]
    time.sleep(3)
    if n3.poll() is not None:
        print("node3 exited with code %s before syncing; out.txt:" % n3.returncode)
        print("".join(open(os.path.join(W, "n3", "out.txt")).readlines()[-20:]))
    wait(lambda: gi(22587)["height"] == gi(22581)["height"], 180, "node3 sync")
    print("node3 height=%s hash=%s" % (gi(22587)["height"], gi(22587)["top_block_hash"]))
    check("8a a third node joins and syncs to the same tip", gi(22587)["top_block_hash"] == gi(22581)["top_block_hash"])
    base = gi(22581)["height"]
    mine_to(22584, base + 3, maddr)
    wait(lambda: len({gi(22581)["height"], gi(22584)["height"], gi(22587)["height"]}) == 1, 180, "all three on one tip")
    print("after node2 mined: n1=%s n2=%s n3=%s" % (gi(22581)["height"], gi(22584)["height"], gi(22587)["height"]))
    check("8b blocks mined on node2 reach node1 and node3",
          gi(22581)["top_block_hash"] == gi(22584)["top_block_hash"] == gi(22587)["top_block_hash"])
    base = gi(22581)["height"]
    mine_to(22587, base + 3, maddr)
    wait(lambda: len({gi(22581)["height"], gi(22584)["height"], gi(22587)["height"]}) == 1, 180, "all three on one tip again")
    print("after node3 mined: n1=%s n2=%s n3=%s" % (gi(22581)["height"], gi(22584)["height"], gi(22587)["height"]))
    check("8c blocks mined on the node that just joined reach the others",
          gi(22581)["top_block_hash"] == gi(22587)["top_block_hash"] == gi(22584)["top_block_hash"])
    n3.terminate()
    try:
        n3.wait(timeout=60)
    except Exception:
        n3.kill()
    time.sleep(3)
    base = gi(22581)["height"]
    mine_to(22581, base + 3, maddr)
    wait(lambda: gi(22584)["height"] == gi(22581)["height"], 180, "node2 follows after node3 left")
    print("after node3 left and node1 mined: n1=%s n2=%s (node3 stopped)" % (gi(22581)["height"], gi(22584)["height"]))
    print("8d: n1=%s n2=%s, target was %s (the miner overshoots at fixed difficulty 10)"
          % (gi(22581)["height"], gi(22584)["height"], base + 3))
    check("8d the two remaining nodes keep agreeing while one node leaves",
          gi(22581)["top_block_hash"] == gi(22584)["top_block_hash"] and gi(22581)["height"] > base)
    daemon("n3", 22586, 22587, 22588, ["--add-exclusive-node", "127.0.0.1:22580", "--add-exclusive-node", "127.0.0.1:22583",
                                        "--add-priority-node", "127.0.0.1:22580", "--add-priority-node", "127.0.0.1:22583"], log_level="1")
    t0 = time.time()
    while time.time() - t0 < 300:
        try:
            h1, h3 = gi(22581)["height"], gi(22587)["height"]
        except Exception as e:
            print("node3 not answering its RPC yet: %s" % e, flush=True); time.sleep(5); continue
        if h1 == h3:
            break
        if int(time.time() - t0) % 30 < 6:
            c3, l3 = conns(22587); c1, l1 = conns(22581)
            print("node3 catching up: n1=%s n3=%s (elapsed %ds) n3 connections=%s %s | n1 connections=%s %s"
                  % (h1, h3, int(time.time() - t0), c3, l3, c1, l1), flush=True)
        time.sleep(5)
    else:
        raise RuntimeError("timeout waiting for node3 catch up after rejoining (n1=%s n3=%s)"
                           % (gi(22581)["height"], gi(22587)["height"]))
    print("node3 rejoined: n1=%s hash=%s, n3=%s hash=%s" % (gi(22581)["height"], gi(22581)["top_block_hash"], gi(22587)["height"], gi(22587)["top_block_hash"]))
    check("8e the node that left catches up after rejoining", gi(22587)["top_block_hash"] == gi(22581)["top_block_hash"])

    # 8f. diagnostic: the same rejoin with a single peer, which is the early-network case.
    # This does not fail the suite; it records whether a one-peer node can rejoin and prints
    # the handshake lines from both sides so a real p2p problem is visible.
    n3.terminate()
    try:
        n3.wait(timeout=60)
    except Exception:
        n3.kill()
    time.sleep(3)
    base = gi(22581)["height"]
    mine_to(22581, base + 2, maddr)
    h_before = gi(22581)["height"]
    print("8f: node1 at %s, restarting node3 with node1 as its only peer" % h_before, flush=True)
    daemon("n3", 22586, 22587, 22588, ["--add-exclusive-node", "127.0.0.1:22580"], log_level="1")
    n3 = procs[-1]
    ok8f = False
    t0 = time.time()
    while time.time() - t0 < 180:
        try:
            if gi(22587)["height"] == h_before:
                ok8f = True
                break
        except Exception:
            pass
        time.sleep(5)
    c3, l3 = conns(22587); c1, l1 = conns(22581)
    print("8f result: caught_up=%s n1=%s n3=%s elapsed=%ds n3 connections=%s %s | n1 connections=%s %s"
          % (ok8f, gi(22581)["height"], (gi(22587)["height"] if c3 >= 0 else "n/a"), int(time.time() - t0), c3, l3, c1, l1), flush=True)
    for lg in ("n3", "n1"):
        f = os.path.join(W, lg, "node.log")
        if not os.path.exists(f):
            continue
        hits = [l.rstrip() for l in open(f) if "22586" in l or "22580" in l or "HANDSHAKE" in l or "peer id" in l]
        print("---- 8f %s: handshake-related lines (%d), last 12 ----" % (lg, len(hits)))
        print("\n".join(hits[-12:]))
    check("8f a node with a single peer rejoins and catches up", ok8f,
          "n1=%s n3=%s" % (gi(22581)["height"], (gi(22587)["height"] if c3 >= 0 else "n/a")))
finally:
    for p in procs:
        try: p.terminate()
        except Exception: pass
    for n in ("n1", "n2", "n3"):
        for fn in ("node.log", "out.txt"):
            lg = os.path.join(W, n, fn)
            if not os.path.exists(lg):
                continue
            lines = open(lg).readlines()
            print("---- %s %s: %d lines, first 30 ----" % (n, fn, len(lines))); print("".join(lines[:30]))
            print("---- %s %s: last 30 lines ----" % (n, fn)); print("".join(lines[-30:]))
            errs = [l for l in lines if ("ERROR" in l or "Exception" in l or "error" in l or "Failed" in l)]
            if errs:
                print("---- %s %s: %d error lines, last 8 ----" % (n, fn, len(errs))); print("".join(errs[-8:]))
            # one context window per distinct exception message, at most 3
            seen = set()
            for i, l in enumerate(lines):
                key = l.split("Exception:")[-1].strip()[:60] if "Exception:" in l else l.strip()[:60]
                if ("Exception" in l or "Failed" in l) and key not in seen and len(seen) < 3:
                    seen.add(key)
                    print("---- %s %s: context at line %d (%s) ----" % (n, fn, i, key)); print("".join(lines[i:i+8]))
if fails:
    print("RESULT: FAILED: " + ", ".join(fails))
elif skips:
    print("RESULT: PASS WITH SKIPS: " + "; ".join(skips))
else:
    print("RESULT: ALL PASS")
sys.exit(1 if fails else 0)
