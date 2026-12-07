package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type realBackend struct {
	app *App

	nodeExe   string
	walletExe string

	nodeDir       string
	walletDir     string
	logDir        string
	daemonURL     string
	walletURL     string
	nodeP2PPort   int
	nodeRPCPort   int
	walletRPCPort int

	mu          sync.Mutex
	nodeCmd     *exec.Cmd
	walletCmd   *exec.Cmd
	walletOpen  bool
	walletName  string
	walletAddr  string
	lastErr     string
	errCode     string
	noProcesses bool // set by the self test: talk to stub servers, never start real processes
}

func newRealBackend(app *App) (*realBackend, error) {
	b := &realBackend{
		app:           app,
		nodeDir:       filepath.Join(app.dataDir, "node"),
		walletDir:     filepath.Join(app.dataDir, "wallets"),
		logDir:        filepath.Join(app.dataDir, "logs"),
		daemonURL:     fmt.Sprintf("http://127.0.0.1:%d/json_rpc", daemonRPCPort),
		walletURL:     fmt.Sprintf("http://127.0.0.1:%d/json_rpc", walletRPCPort),
		nodeP2PPort:   22580,
		nodeRPCPort:   daemonRPCPort,
		walletRPCPort: walletRPCPort,
	}
	for _, d := range []string{b.nodeDir, b.walletDir, b.logDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return b, fmt.Errorf("cannot create %s: %v", d, err)
		}
	}
	b.nodeExe = findBinary("tecnocoind")
	b.walletExe = findBinary("tecnocoin-wallet-rpc")
	if b.nodeExe == "" || b.walletExe == "" {
		msg := "tecnocoind.exe and tecnocoin-wallet-rpc.exe were not found next to this program. Put them in the bin folder beside TecnoCoin.exe (or in the same folder)."
		b.lastErr = msg
		app.logf("ERROR: %s", msg)
		return b, errors.New(msg)
	}
	app.logf("node: %s", b.nodeExe)
	app.logf("wallet: %s", b.walletExe)

	if !b.noProcesses {
		go b.startNode()
	}
	return b, nil
}

// findBinary looks for name(.exe) next to the program, in bin\, and one level up.
func findBinary(name string) string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	base := filepath.Dir(exe)
	names := []string{name, name + ".exe"}
	var dirs []string
	dirs = append(dirs, filepath.Join(base, "bin"), base, filepath.Join(base, "..", "bin"), filepath.Join(base, ".."))
	if env := os.Getenv("TECNOCOIN_HOME"); env != "" {
		dirs = append([]string{env, filepath.Join(env, "bin")}, dirs...)
	}
	for _, d := range dirs {
		for _, n := range names {
			p := filepath.Join(d, n)
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				abs, _ := filepath.Abs(p)
				return abs
			}
		}
	}
	return ""
}

// ---------- process control ----------

func (b *realBackend) startNode() {
	if b.noProcesses {
		return
	}
	// If a node from an earlier run is still alive on our RPC port, use it instead of failing.
	var existing daemonInfo
	if err := rpcCall(b.daemonURL, "get_info", nil, &existing); err == nil {
		b.app.logf("a node is already running on 127.0.0.1:%d, using it", b.nodeRPCPort)
		return
	}
	if portBusy(b.nodeRPCPort) {
		b.lastErr = fmt.Sprintf("port %d is used by another program; close it and start TecnoCoin again", b.nodeRPCPort)
		b.errCode = "port"
		b.app.logf("ERROR: %s", b.lastErr)
		return
	}
	b.mu.Lock()
	if b.nodeCmd != nil {
		b.mu.Unlock()
		return
	}
	args := []string{
		"--data-dir", b.nodeDir,
		"--rpc-bind-ip", "127.0.0.1",
		"--rpc-bind-port", strconv.Itoa(b.nodeRPCPort),
		"--p2p-bind-port", strconv.Itoa(b.nodeP2PPort),
		"--add-peer", b.app.peer,
		"--no-zmq",
		"--non-interactive",
		"--log-file", filepath.Join(b.logDir, "tecnocoind.log"),
	}
	cmd := exec.Command(b.nodeExe, args...)
	logFile, err := os.OpenFile(filepath.Join(b.logDir, "tecnocoind.out.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err == nil {
		cmd.Stdout, cmd.Stderr = logFile, logFile
	}
	hideWindow(cmd)
	if err := cmd.Start(); err != nil {
		b.lastErr = "cannot start the node: " + err.Error()
		b.app.logf("ERROR: %s", b.lastErr)
		b.mu.Unlock()
		return
	}
	b.nodeCmd = cmd
	b.mu.Unlock()
	b.app.logf("node started (pid %d), connecting to %s", cmd.Process.Pid, b.app.peer)

	go func() {
		err := cmd.Wait()
		b.mu.Lock()
		b.nodeCmd = nil
		b.mu.Unlock()
		if err != nil {
			b.app.logf("node stopped: %v", err)
		} else {
			b.app.logf("node stopped")
		}
	}()
}

func (b *realBackend) nodeRunning() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.nodeCmd != nil
}

func (b *realBackend) ensureWalletRPC() error {
	if b.noProcesses {
		return nil
	}
	var ver struct {
		Version int `json:"version"`
	}
	if err := rpcCall(b.walletURL, "get_version", nil, &ver); err == nil {
		return nil
	}
	if portBusy(b.walletRPCPort) {
		return uiErr("port", fmt.Sprintf("port %d is used by another program; close it and start TecnoCoin again", b.walletRPCPort))
	}
	b.mu.Lock()
	if b.walletCmd != nil {
		b.mu.Unlock()
		return nil
	}
	if b.walletExe == "" {
		b.mu.Unlock()
		return uiErr("binary", "tecnocoin-wallet-rpc.exe was not found")
	}
	args := []string{
		"--rpc-bind-ip", "127.0.0.1",
		"--rpc-bind-port", strconv.Itoa(b.walletRPCPort),
		"--daemon-address", fmt.Sprintf("127.0.0.1:%d", b.nodeRPCPort),
		"--wallet-dir", b.walletDir,
		"--disable-rpc-login",
		"--log-file", filepath.Join(b.logDir, "wallet-rpc.log"),
	}
	cmd := exec.Command(b.walletExe, args...)
	logFile, err := os.OpenFile(filepath.Join(b.logDir, "wallet-rpc.out.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err == nil {
		cmd.Stdout, cmd.Stderr = logFile, logFile
	}
	hideWindow(cmd)
	if err := cmd.Start(); err != nil {
		b.mu.Unlock()
		return fmt.Errorf("cannot start the wallet service: %v", err)
	}
	b.walletCmd = cmd
	b.mu.Unlock()
	b.app.logf("wallet service started (pid %d)", cmd.Process.Pid)

	go func() {
		err := cmd.Wait()
		b.mu.Lock()
		b.walletCmd = nil
		b.walletOpen = false
		b.mu.Unlock()
		if err != nil {
			b.app.logf("wallet service stopped: %v", err)
		}
	}()

	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		var out struct {
			Version int `json:"version"`
		}
		if err := rpcCall(b.walletURL, "get_version", nil, &out); err == nil {
			b.app.logf("wallet service ready")
			return nil
		}
		time.Sleep(700 * time.Millisecond)
	}
	return uiErr("service", "the wallet service did not start in time")
}

// ---------- JSON-RPC ----------

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("rpc error %d", e.Code)
}

func rpcCall(url, method string, params any, out any) error {
	payload := map[string]any{"jsonrpc": "2.0", "id": "0", "method": method}
	if params != nil {
		payload["params"] = params
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Post(url, "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	var envelope struct {
		Result json.RawMessage `json:"result"`
		Error  *rpcError       `json:"error"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return fmt.Errorf("unexpected reply from the local service (http %d)", resp.StatusCode)
	}
	if envelope.Error != nil && envelope.Error.Message != "" {
		return envelope.Error
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("local service error (http %d)", resp.StatusCode)
	}
	if out != nil && len(envelope.Result) > 0 {
		return json.Unmarshal(envelope.Result, out)
	}
	return nil
}

// ---------- state ----------

type daemonInfo struct {
	Height       int64  `json:"height"`
	TargetHeight int64  `json:"target_height"`
	Status       string `json:"status"`
	Synchronized bool   `json:"synchronized"`
	Nettype      string `json:"nettype"`
}

func (b *realBackend) State() (State, error) {
	st := State{
		Peer:  b.app.peer,
		Ready: b.nodeExe != "" && b.walletExe != "",
		Data:  b.app.dataDir,
	}
	b.mu.Lock()
	st.Error = b.lastErr
	st.ErrorCode = b.errCode
	open := b.walletOpen
	st.Wallet.Name = b.walletName
	st.Wallet.Address = b.walletAddr
	b.mu.Unlock()

	st.Wallet.Open = open
	st.Wallet.Wallets = listWallets(b.walletDir)

	if !st.Ready {
		return st, nil
	}

	var info daemonInfo
	if err := rpcCall(b.daemonURL, "get_info", nil, &info); err == nil {
		st.Node.Running = true
		st.Node.Height = info.Height
		st.Node.Target = info.TargetHeight
		st.Node.Status = info.Status
		st.Node.Syncing = !info.Synchronized
	} else {
		st.Node.Status = "starting"
	}

	var conns struct {
		Connections []json.RawMessage `json:"connections"`
	}
	if err := rpcCall(b.daemonURL, "get_connections", nil, &conns); err == nil {
		st.Node.Peers = len(conns.Connections)
	}

	var mining struct {
		Active  bool        `json:"active"`
		Speed   json.Number `json:"speed"`
		Threads int         `json:"threads_count"`
	}
	if err := rpcCall(b.daemonURL, "mining_status", nil, &mining); err == nil {
		st.Node.Mining = mining.Active
		st.Node.Threads = mining.Threads
		if s, err := strconv.ParseFloat(mining.Speed.String(), 64); err == nil && mining.Active {
			st.Node.Hashrate = formatHashrate(s)
		}
	}

	if open {
		var bal struct {
			Balance         json.Number `json:"balance"`
			UnlockedBalance json.Number `json:"unlocked_balance"`
		}
		if err := rpcCall(b.walletURL, "get_balance", map[string]any{"account_index": 0}, &bal); err == nil {
			st.Wallet.Balance = atomicToTEC(bal.Balance.String())
			st.Wallet.Unlocked = atomicToTEC(bal.UnlockedBalance.String())
		} else {
			st.Error = "wallet: " + err.Error()
		}
	}
	return st, nil
}

func formatHashrate(h float64) string {
	switch {
	case h >= 1e9:
		return fmt.Sprintf("%.2f GH/s", h/1e9)
	case h >= 1e6:
		return fmt.Sprintf("%.2f MH/s", h/1e6)
	case h >= 1e3:
		return fmt.Sprintf("%.2f kH/s", h/1e3)
	default:
		return fmt.Sprintf("%.0f H/s", h)
	}
}

func portBusy(port int) bool {
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 700*time.Millisecond)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

func listWallets(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		n := e.Name()
		if strings.HasSuffix(n, ".keys") {
			out = append(out, strings.TrimSuffix(n, ".keys"))
		}
	}
	sort.Strings(out)
	return out
}

// ---------- wallet actions ----------

func (b *realBackend) CreateWallet(name, password string) (string, error) {
	name, err := normalizeWalletName(name)
	if err != nil {
		return "", err
	}
	if err := checkPassword(password); err != nil {
		return "", err
	}
	if err := b.ensureWalletRPC(); err != nil {
		return "", err
	}
	b.mu.Lock()
	already := b.walletOpen
	b.mu.Unlock()
	if already {
		return "", uiErr("walletopen", "a wallet is already open, close it first")
	}
	if err := rpcCall(b.walletURL, "create_wallet", map[string]any{
		"filename": name, "password": password, "language": "English",
	}, nil); err != nil {
		return "", friendlyWalletError(err)
	}
	var key struct {
		Key string `json:"key"`
	}
	if err := rpcCall(b.walletURL, "query_key", map[string]any{"key_type": "mnemonic"}, &key); err != nil {
		return "", friendlyWalletError(err)
	}
	b.setWalletOpen(name)
	b.app.logf("wallet %q created; the 25 words were shown once", name)
	if err := rpcCall(b.walletURL, "auto_refresh", map[string]any{"enable": true, "period": 30}, nil); err != nil {
		b.app.logf("auto refresh could not be enabled: %v", err)
	}
	return strings.TrimSpace(key.Key), nil
}

func (b *realBackend) RestoreWallet(name, password, seed string) error {
	name, err := normalizeWalletName(name)
	if err != nil {
		return err
	}
	if err := checkPassword(password); err != nil {
		return err
	}
	seed, err = checkSeed(seed)
	if err != nil {
		return err
	}
	if err := b.ensureWalletRPC(); err != nil {
		return err
	}
	b.mu.Lock()
	already := b.walletOpen
	b.mu.Unlock()
	if already {
		return uiErr("walletopen", "a wallet is already open, close it first")
	}
	if err := rpcCall(b.walletURL, "restore_wallet", map[string]any{
		"filename": name, "password": password, "seed": seed,
		"restore_height": 0, "language": "English",
	}, nil); err != nil {
		return friendlyWalletError(err)
	}
	b.setWalletOpen(name)
	b.app.logf("wallet %q restored from the recovery words", name)
	if err := rpcCall(b.walletURL, "auto_refresh", map[string]any{"enable": true, "period": 30}, nil); err != nil {
		b.app.logf("auto refresh could not be enabled: %v", err)
	}
	return nil
}

func (b *realBackend) OpenWallet(name, password string) error {
	name, err := normalizeWalletName(name)
	if err != nil {
		return err
	}
	if err := b.ensureWalletRPC(); err != nil {
		return err
	}
	if err := rpcCall(b.walletURL, "open_wallet", map[string]any{"filename": name, "password": password}, nil); err != nil {
		return friendlyWalletError(err)
	}
	b.setWalletOpen(name)
	b.app.logf("wallet %q opened", name)
	if err := rpcCall(b.walletURL, "auto_refresh", map[string]any{"enable": true, "period": 30}, nil); err != nil {
		b.app.logf("auto refresh could not be enabled: %v", err)
	}
	return nil
}

func (b *realBackend) setWalletOpen(name string) {
	var addr struct {
		Address string `json:"address"`
	}
	_ = rpcCall(b.walletURL, "get_address", map[string]any{"account_index": 0}, &addr)
	b.mu.Lock()
	b.walletOpen = true
	b.walletName = name
	b.walletAddr = addr.Address
	b.mu.Unlock()
}

func (b *realBackend) CloseWallet() error {
	b.mu.Lock()
	open := b.walletOpen
	b.mu.Unlock()
	if !open {
		return nil
	}
	_ = rpcCall(b.walletURL, "store_wallet", nil, nil)
	if err := rpcCall(b.walletURL, "close_wallet", nil, nil); err != nil {
		return friendlyWalletError(err)
	}
	b.mu.Lock()
	b.walletOpen, b.walletName, b.walletAddr = false, "", ""
	b.mu.Unlock()
	b.app.logf("wallet closed")
	return nil
}

func (b *realBackend) Send(address, amountTEC string) (string, string, error) {
	address = strings.TrimSpace(address)
	if !validAddress(address) {
		return "", "", uiErr("addr", "the address does not look like a TecnoCoin address (97 characters starting with T)")
	}
	atomic, err := tecToAtomic(amountTEC)
	if err != nil {
		return "", "", err
	}
	b.mu.Lock()
	open := b.walletOpen
	b.mu.Unlock()
	if !open {
		return "", "", uiErr("nowallet", "open a wallet first")
	}
	params := map[string]any{
		"destinations":  []map[string]any{{"amount": json.Number(atomic), "address": address}},
		"account_index": 0,
		"priority":      0,
		"get_tx_key":    true,
	}
	var res struct {
		TxHash string      `json:"tx_hash"`
		Fee    json.Number `json:"fee"`
	}
	if err := rpcCall(b.walletURL, "transfer", params, &res); err != nil {
		return "", "", friendlyWalletError(err)
	}
	b.app.logf("sent %s TEC, txid %s", amountTEC, res.TxHash)
	return res.TxHash, atomicToTEC(res.Fee.String()), nil
}

// ---------- mining ----------

func (b *realBackend) StartMining(threads int) error {
	if threads < 1 {
		threads = 1
	}
	if threads > 64 {
		threads = 64
	}
	b.mu.Lock()
	addr := b.walletAddr
	b.mu.Unlock()
	if addr == "" {
		return uiErr("nowallet", "open your wallet first: mining pays the open wallet's address")
	}
	var info daemonInfo
	if err := rpcCall(b.daemonURL, "get_info", nil, &info); err != nil {
		return uiErr("nodenotready", "the node is still starting, try again in a moment")
	}
	if !info.Synchronized && info.Height < info.TargetHeight {
		b.app.logf("note: the node is not fully synced yet (height %d of %d), mining can still start", info.Height, info.TargetHeight)
	}
	err := rpcCall(b.daemonURL, "start_mining", map[string]any{
		"miner_address":        addr,
		"threads_count":        threads,
		"do_background_mining": false,
		"ignore_battery":       true,
	}, nil)
	if err != nil {
		return err
	}
	b.app.logf("mining started with %d thread(s) to %s", threads, addr)
	return nil
}

func (b *realBackend) StopMining() error {
	if err := rpcCall(b.daemonURL, "stop_mining", nil, nil); err != nil {
		return err
	}
	b.app.logf("mining stopped")
	return nil
}

// ---------- shutdown ----------

func (b *realBackend) Shutdown() {
	b.app.logf("shutting down")
	_ = rpcCall(b.daemonURL, "stop_mining", nil, nil)
	b.mu.Lock()
	open := b.walletOpen
	b.mu.Unlock()
	if open {
		_ = rpcCall(b.walletURL, "store_wallet", nil, nil)
	}
	_ = rpcCall(b.daemonURL, "stop_daemon", nil, nil)
	time.Sleep(3 * time.Second)

	b.mu.Lock()
	wcmd, ncmd := b.walletCmd, b.nodeCmd
	b.mu.Unlock()
	if wcmd != nil && wcmd.Process != nil {
		_ = wcmd.Process.Kill()
	}
	if ncmd != nil && ncmd.Process != nil {
		_ = ncmd.Process.Kill()
	}
}

func friendlyWalletError(err error) error {
	msg := err.Error()
	low := strings.ToLower(msg)
	switch {
	case strings.Contains(low, "invalid password"):
		return uiErr("wrongpass", "wrong password")
	case strings.Contains(low, "wallet already exists") || strings.Contains(low, "file exists"):
		return uiErr("walletexists", "a wallet with that name already exists, choose another name")
	case strings.Contains(low, "failed to open wallet"):
		return uiErr("walletfail", "the wallet could not be opened: check the name and the password")
	case strings.Contains(low, "not enough money") || strings.Contains(low, "not enough unlocked"):
		return uiErr("funds", "not enough spendable balance. Coins mined need 60 confirmations (about 30 minutes) before they can be spent")
	case strings.Contains(low, "failed to connect"):
		return uiErr("nodenotready", "the node is not reachable yet, wait for it to start")
	}
	return err
}
