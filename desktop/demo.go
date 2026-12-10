package main

import (
	"errors"
	"strings"
	"sync"
	"time"
)

// demoBackend simulates a node and a wallet so the interface can be shown and tested without
// the real binaries. It never touches the disk or the network.
type demoBackend struct {
	app *App

	mu      sync.Mutex
	open    bool
	name    string
	addr    string
	balance int64 // atomic
	mining  bool
	threads int
	poolOn  bool
	poolThr int
	height  int64
	peers   int
	started time.Time
	sent    []string
}

const demoAddress = "T6TGVtyrD1D7MhgeHwEdkNFSKUsCeLF9RBKqjCnwbsub8ZpuvZpCUKsVXQYujdnb2KDeUGniKXE29dpPLGJjFEb62ykfEk4cb"

var demoSeed = []string{
	"demo", "only", "never", "use", "these", "words", "for", "a", "real", "wallet",
	"they", "are", "printed", "so", "the", "interface", "can", "be", "checked", "without",
	"risking", "any", "actual", "money", "here",
}

func newDemoBackend(app *App) *demoBackend {
	return &demoBackend{app: app, height: 18640, peers: 3, started: time.Now()}
}

func (d *demoBackend) State() (State, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.mining {
		d.height += 1
	}
	st := State{
		Peer:  d.app.peer,
		Demo:  true,
		Ready: true,
		Data:  d.app.dataDir,
	}
	st.Node = NodeState{
		Running: true,
		Height:  d.height,
		Target:  d.height,
		Peers:   d.peers,
		Mining:  d.mining,
		Threads: d.threads,
		Status:  "OK",
		TopHash: "d0ca2f0e7834afc707e71b30e6942101084f6f5498ab80720da2ecde251b1f27",
		Nettype: "mainnet",
	}
	if d.mining {
		st.Node.Hashrate = formatHashrate(float64(d.threads) * 214.0 * 1000)
	}
	st.Wallet.Open = d.open
	st.Wallet.Name = d.name
	st.Wallet.Address = d.addr
	if d.open {
		st.Wallet.Balance = atomicToTEC(intToString(d.balance))
		st.Wallet.Unlocked = atomicToTEC(intToString(d.balance))
		st.Wallet.Locked = "0"
	}
	st.Wallet.Wallets = []string{"demo-wallet"}
	st.Pool = PoolState{
		Available: true,
		Running:   d.poolOn,
		URL:       d.app.pool,
		Threads:   d.poolThr,
	}
	if d.poolOn {
		st.Pool.Hashrate = formatHashrate(float64(d.poolThr) * 198.0 * 1000)
		st.Pool.Accepted = int(d.height % 7)
		st.Pool.Uptime = "2m10s"
	}
	st.Update = d.app.UpdateState()
	return st, nil
}

func (d *demoBackend) CreateWallet(name, password string) (string, error) {
	name, err := normalizeWalletName(name)
	if err != nil {
		return "", err
	}
	if err := checkPassword(password); err != nil {
		return "", err
	}
	d.mu.Lock()
	d.open, d.name, d.addr = true, name, demoAddress
	d.mu.Unlock()
	d.app.logf("demo: wallet %q created", name)
	return strings.Join(demoSeed, " "), nil
}

func (d *demoBackend) RestoreWallet(name, password, seed string) error {
	name, err := normalizeWalletName(name)
	if err != nil {
		return err
	}
	if err := checkPassword(password); err != nil {
		return err
	}
	if _, err := checkSeed(seed); err != nil {
		return err
	}
	d.mu.Lock()
	d.open, d.name, d.addr = true, name, demoAddress
	d.mu.Unlock()
	d.app.logf("demo: wallet %q restored", name)
	return nil
}

func (d *demoBackend) OpenWallet(name, password string) error {
	if err := checkPassword(password); err != nil {
		return err
	}
	d.mu.Lock()
	d.open, d.name, d.addr = true, name, demoAddress
	d.mu.Unlock()
	return nil
}

// WalletHasNoPassword is always false here: the simulated wallet has no keys file.
func (d *demoBackend) WalletHasNoPassword() bool { return false }

func (d *demoBackend) CloseWallet() error {
	d.mu.Lock()
	d.open = false
	d.mu.Unlock()
	return nil
}

func (d *demoBackend) ChangeWalletPassword(oldPassword, newPassword string) error {
	if err := checkPassword(newPassword); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.open {
		return uiErr("nowallet", "open a wallet first")
	}
	d.app.logf("demo: the wallet password was changed")
	return nil
}

func (d *demoBackend) RescanBlockchain() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.open {
		return uiErr("nowallet", "open a wallet first")
	}
	d.app.logf("demo: full rescan requested")
	return nil
}

func (d *demoBackend) StartNode() error {
	return nil
}

func (d *demoBackend) ReconnectDaemon() error {
	d.app.logf("demo: the wallet reached the node")
	return nil
}

func (d *demoBackend) Send(address, amountTEC string) (string, string, error) {
	if !validAddress(address) {
		return "", "", errors.New("the address does not look like a TecnoCoin address (97 characters starting with T)")
	}
	atomic, err := tecToAtomic(amountTEC)
	if err != nil {
		return "", "", err
	}
	value := parseInt(atomic)
	d.mu.Lock()
	defer d.mu.Unlock()
	if value > d.balance {
		return "", "", errors.New("not enough spendable balance (demo)")
	}
	d.balance -= value
	d.sent = append(d.sent, address)
	return "demo0000000000000000000000000000000000000000000000000000000000", "0.00012", nil
}

func (d *demoBackend) StartMining(threads int) error {
	if threads < 1 {
		threads = 1
	}
	d.mu.Lock()
	d.mining, d.threads = true, threads
	d.mu.Unlock()
	return nil
}

func (d *demoBackend) StopMining() error {
	d.mu.Lock()
	d.mining = false
	d.mu.Unlock()
	return nil
}

func (d *demoBackend) StartPoolMining(threads int) error {
	if threads < 1 {
		threads = 1
	}
	d.mu.Lock()
	d.mining, d.poolOn, d.poolThr = false, true, threads
	d.mu.Unlock()
	return nil
}

func (d *demoBackend) StopPoolMining() error {
	d.mu.Lock()
	d.poolOn = false
	d.mu.Unlock()
	return nil
}

func (d *demoBackend) WalletFile() string { return "" }

func (d *demoBackend) Shutdown() {}
