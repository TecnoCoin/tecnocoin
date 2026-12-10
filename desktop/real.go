package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	neturl "net/url"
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

	nodeDir       string // the node's data folder: the same <app folder>\data the launcher uses
	walletDir     string
	logDir        string
	daemonURL     string
	daemonURI     string // http://host:port with no path: the daemon's plain URI endpoints
	walletURL     string
	nodeP2PPort   int
	nodeRPCPort   int
	walletRPCPort int

	mu            sync.Mutex
	nodeCmd       *exec.Cmd
	walletCmd     *exec.Cmd
	walletOpen    bool
	walletNoPass  bool // the open wallet's keys file stores secret keys unencrypted
	walletName    string
	walletAddr    string
	restoreHeight int64 // the restore height this app last set; -1 until it sets one
	lastErr       string
	errCode       string
	noProcesses   bool // set by the self test: talk to stub servers, never start real processes
	reusedNode    bool // true when an already running node answered on our RPC port
	lastConns     string
	nodeAnswered  bool // the daemon has answered get_info at least once on this run
	pool          *poolMiner
}

func newRealBackend(app *App) (*realBackend, error) {
	b := &realBackend{
		app:           app,
		nodeDir:       app.dataDir,
		walletDir:     filepath.Join(app.dataDir, "wallets"),
		logDir:        filepath.Join(app.dataDir, "logs"),
		daemonURL:     fmt.Sprintf("http://127.0.0.1:%d/json_rpc", daemonRPCPort),
		daemonURI:     fmt.Sprintf("http://127.0.0.1:%d", daemonRPCPort),
		walletURL:     fmt.Sprintf("http://127.0.0.1:%d/json_rpc", walletRPCPort),
		nodeP2PPort:   22580,
		nodeRPCPort:   daemonRPCPort,
		walletRPCPort: walletRPCPort,
		restoreHeight: -1,
	}
	for _, d := range []string{b.nodeDir, b.walletDir, b.logDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return b, fmt.Errorf("cannot create %s: %v", d, err)
		}
	}
	slog.Stage("folders: node, wallets, logs created under %s", app.dataDir)
	b.nodeExe = findBinary("tecnocoind")
	b.walletExe = findBinary("tecnocoin-wallet-rpc")
	slog.Stage("binaries: node=%q wallet=%q", b.nodeExe, b.walletExe)
	if b.nodeExe == "" || b.walletExe == "" {
		msg := "tecnocoind.exe and tecnocoin-wallet-rpc.exe were not found next to this program. Put them in the bin folder beside TecnoCoin.exe (or in the same folder)."
		b.lastErr = msg
		return b, errors.New(msg)
	}
	app.logf("node: %s", b.nodeExe)
	app.logf("wallet: %s", b.walletExe)

	// The pool miner is a separate program (xmrig). Without it the pool button
	// says so instead of failing later.
	xmrig := findBinary("xmrig")
	b.pool = newPoolMiner(app, app.pool, xmrig)
	if xmrig == "" {
		app.logf("pool: xmrig was not found next to the program, so pool mining is not available in this copy")
	} else {
		app.logf("pool: %s", xmrig)
	}

	if !b.noProcesses && !app.deferNodeStart {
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
		b.mu.Lock()
		b.reusedNode = true
		b.mu.Unlock()
		b.app.logf("WARNING: a node was already running on 127.0.0.1:%d, so it was adopted instead of started. Its command line and flags are not ours.", b.nodeRPCPort)
		slog.Stage("node: adopted an existing node on 127.0.0.1:%d (not started by this app)", b.nodeRPCPort)
		b.checkP2P()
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
		"--p2p-bind-ip", "0.0.0.0",
		"--p2p-bind-port", strconv.Itoa(b.nodeP2PPort),
		"--add-peer", b.app.peer,
		"--add-priority-node", b.app.peer,
		"--no-igd",
		"--no-zmq",
		"--non-interactive",
		"--log-level", "1",
		"--log-file", filepath.Join(b.logDir, "tecnocoind.log"),
	}
	b.app.logf("node command: %s %s", b.nodeExe, strings.Join(args, " "))
	slog.Stage("node command: %s %s", b.nodeExe, strings.Join(args, " "))
	cmd := exec.Command(b.nodeExe, args...)
	// The RandomX dataset needs about 2 GB. On a PC without that much free,
	// light mode is the difference between mining and a dead node.
	cmd.Env = os.Environ()
	if mb := freeMemoryMB(); mb > 0 && mb < 3000 {
		cmd.Env = append(cmd.Env, "MONERO_RANDOMX_UMASK=4")
		b.app.logf("%d MB of free memory: the node will mine in light mode", mb)
	}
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
	slog.Stage("node launched (pid %d)", cmd.Process.Pid)
	b.checkP2P()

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

// StartNode launches the node unless it is already running. The native window
// calls this once it is on screen, so a slow node start cannot delay the UI.
func (b *realBackend) StartNode() error {
	if b.noProcesses {
		return nil
	}
	go b.startNode()
	return nil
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
		return uiErr("binary", "tecnocoin-wallet-rpc was not found in the bin folder")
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
	slog.Stage("wallet service launched (pid %d)", cmd.Process.Pid)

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
			slog.Stage("wallet service ready")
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
	return rpcCallWithin(url, method, params, out, 60*time.Second)
}

// rpcCallWithin is rpcCall with its own deadline. The status refresh uses short
// ones: one slow local service must not hold up the whole screen.
func rpcCallWithin(url, method string, params, out any, timeout time.Duration) error {
	if err := rpcCallRawTimeout(url, method, params, out, timeout); err != nil {
		return fmt.Errorf("%s at %s: %w", method, urlHost(url), err)
	}
	return nil
}

// urlHost names the local service an RPC went to, so an error always says which one.
func urlHost(raw string) string {
	u, err := neturl.Parse(raw)
	if err != nil || u.Host == "" {
		return raw
	}
	return u.Host
}

func rpcCallRaw(url, method string, params any, out any) error {
	return rpcCallRawTimeout(url, method, params, out, 60*time.Second)
}

func rpcCallRawTimeout(url, method string, params any, out any, timeout time.Duration) error {
	payload := map[string]any{"jsonrpc": "2.0", "id": "0", "method": method}
	if params != nil {
		payload["params"] = params
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: timeout}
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

// daemonStatusError is the daemon refusing a call in its own words. The mining
// endpoints are plain URI handlers: they answer {"status":"OK"} on success and a
// sentence such as "BUSY", "Already mining" or "Failed, wrong address" when they
// will not do it. There is no json-rpc error envelope on that path.
type daemonStatusError struct{ Status string }

func (e *daemonStatusError) Error() string { return e.Status }

// daemonRoot is the daemon's base address with no path on it.
func (b *realBackend) daemonRoot() string {
	if b.daemonURI != "" {
		return b.daemonURI
	}
	return strings.TrimSuffix(b.daemonURL, "/json_rpc")
}

// rpcURI posts a bare JSON body to one of the daemon's plain HTTP endpoints and
// carries its "status" string back as an error when it is not "OK". The mining
// calls are registered on the daemon as URI handlers only: they are absent from
// the /json_rpc method table, so asking for them there answers -32601 "Method
// not found" no matter what the daemon is doing.
func rpcURI(root, path string, body any, out any) error {
	return rpcURIWithin(root, path, body, out, 30*time.Second)
}

func rpcURIWithin(root, path string, body any, out any, timeout time.Duration) error {
	payload := []byte("{}")
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return err
		}
		payload = encoded
	}
	client := &http.Client{Timeout: timeout}
	resp, err := client.Post(root+path, "application/json", bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("%s at %s: %w", path, urlHost(root), err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	var answer struct {
		Status string    `json:"status"`
		Error  *rpcError `json:"error"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil {
		return fmt.Errorf("%s answered something unreadable (http %d)", path, resp.StatusCode)
	}
	if answer.Error != nil && answer.Error.Message != "" {
		return answer.Error
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s refused the call (http %d)", path, resp.StatusCode)
	}
	if answer.Status != "" && answer.Status != "OK" {
		return &daemonStatusError{Status: answer.Status}
	}
	if out != nil {
		return json.Unmarshal(raw, out)
	}
	return nil
}

// miningRefusal turns the daemon's refusal into what the screen should say, and
// reports nil when the refusal is one we can ignore: "Already mining" is the
// state the caller asked for.
func miningRefusal(err error, peers int) error {
	var status *daemonStatusError
	if !errors.As(err, &status) {
		return err
	}
	switch status.Status {
	case "BUSY":
		// The daemon answers BUSY while it does not consider itself synchronized
		// with the network. On monero that flag starts false and only turns true
		// once a peer connection has completed a sync, so with no peer at all it
		// stays false forever and mining is refused no matter the height.
		if peers == 0 {
			return uiErr("nopeer", "the node is not connected to any peer yet, and the daemon will not mine until it has synced with the network. Check that the seed node is reachable, then try again.")
		}
		return uiErr("miningbusy", "the node is still syncing with the network, so the daemon will not mine yet. Try again when the node indicator turns green.")
	case "Already mining":
		return nil
	}
	return err
}

// founderAddress is the public founder address this chain's block 0 pays.
// It is public: the seed behind it never leaves the founder's machine.
const founderAddress = "T6TGVtyrD1D7MhgeHwEdkNFSKUsCeLF9RBKqjCnwbsub8ZpuvZpCUKsVXQYujdnb2KDeUGniKXE29dpPLGJjFEb62ykfEk4cb"

// founderMatch says whether an address is the founder address, so the screen can
// say plainly when a restored wallet is not the one that holds the premine.
func founderMatch(addr string) string {
	addr = strings.TrimSpace(addr)
	switch {
	case addr == "":
		return ""
	case addr == founderAddress:
		return "match"
	default:
		return "other"
	}
}

// logWalletIdentity writes the wallet's own address and scan height next to the
// founder address, so a restored wallet proves what it is instead of showing a
// silent zero.
func (b *realBackend) logWalletIdentity(stage string) {
	var addr struct {
		Address string `json:"address"`
	}
	if err := rpcCall(b.walletURL, "get_address", map[string]any{"account_index": 0}, &addr); err != nil {
		b.app.logf("%s: could not read the wallet address: %v", stage, err)
		return
	}
	b.mu.Lock()
	b.walletAddr = addr.Address
	b.mu.Unlock()
	switch founderMatch(addr.Address) {
	case "match":
		b.app.logf("%s: address %s matches the founder address", stage, addr.Address)
	case "other":
		b.app.logf("%s: address %s is NOT the founder address %s", stage, addr.Address, founderAddress)
	default:
		b.app.logf("%s: the wallet reported an empty address", stage)
	}
	var h struct {
		Height int64 `json:"height"`
	}
	if err := rpcCall(b.walletURL, "get_height", nil, &h); err == nil {
		b.app.logf("%s: wallet scan height %d", stage, h.Height)
	} else {
		b.app.logf("%s: could not read the wallet scan height: %v", stage, err)
	}
}

// ---------- connections ----------

type connEntry struct {
	Address  string `json:"address"`
	Host     string `json:"host"`
	Port     string `json:"port"`
	Incoming bool   `json:"incoming"`
	Height   int64  `json:"height"`
	State    string `json:"state"`
	PeerID   string `json:"peer_id"`
}

func connAddr(c connEntry) string {
	if c.Address != "" {
		return c.Address
	}
	if c.Host != "" {
		return c.Host + ":" + c.Port
	}
	return "?"
}

func shortID(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

// logConnections writes one line per peer when the set changes, so the number
// on screen can always be traced to actual connections.
func (b *realBackend) logConnections(list []connEntry) {
	var sb strings.Builder
	for _, c := range list {
		fmt.Fprintf(&sb, "%s|%v|%s|%d;", connAddr(c), c.Incoming, c.State, c.Height)
	}
	sig := sb.String()
	b.mu.Lock()
	changed := sig != b.lastConns
	b.lastConns = sig
	b.mu.Unlock()
	if !changed {
		return
	}
	if len(list) == 0 {
		b.app.logf("peers: none")
		return
	}
	for _, c := range list {
		b.app.logf("peer: %s incoming=%v state=%s height=%d id=%s", connAddr(c), c.Incoming, c.State, c.Height, shortID(c.PeerID))
	}
}

// logBindLines copies the daemon's own bind lines into the activity log, so the
// actual address the node bound to is visible instead of guessed.
func (b *realBackend) logBindLines() {
	p := filepath.Join(b.logDir, "tecnocoind.log")
	f, err := os.Open(p)
	if err != nil {
		b.app.logf("daemon log: cannot read %s: %v", p, err)
		return
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil {
		const window = 128 * 1024
		if st.Size() > window {
			f.Seek(st.Size()-window, 0)
		}
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return
	}
	lines := strings.Split(string(data), "\n")
	n := 0
	for i := len(lines) - 1; i >= 0 && n < 6; i-- {
		l := strings.TrimSpace(lines[i])
		if strings.Contains(l, "Binding on") || strings.Contains(l, "P2P") || strings.Contains(l, "p2p") {
			b.app.logf("daemon log: %s", l)
			n++
		}
	}
	if n == 0 {
		b.app.logf("daemon log: no bind line yet in %s", p)
	}
}

// checkP2P reports whether the node really listens for peers, instead of
// leaving us to guess from a log line.
func (b *realBackend) checkP2P() {
	go func() {
		time.Sleep(3 * time.Second)
		if portBusy(b.nodeP2PPort) {
			b.app.logf("p2p: port %d accepts a connection after start (checked from this machine only, so it does not prove the bind address)", b.nodeP2PPort)
			slog.Stage("p2p: port %d accepts a connection", b.nodeP2PPort)
		} else {
			b.app.logf("ERROR: nothing is listening on port %d three seconds after start; the node did not bind p2p", b.nodeP2PPort)
			slog.Stage("p2p: no listener on port %d after 3s", b.nodeP2PPort)
		}
		b.logBindLines()
	}()
}

// ---------- state ----------

type daemonInfo struct {
	Height       int64  `json:"height"`
	TargetHeight int64  `json:"target_height"`
	Status       string `json:"status"`
	Synchronized bool   `json:"synchronized"`
	Nettype      string `json:"nettype"`
	TopBlockHash string `json:"top_block_hash"`
	BusySyncing  bool   `json:"busy_syncing"`

	OutgoingConnections int `json:"outgoing_connections_count"`
	IncomingConnections int `json:"incoming_connections_count"`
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
	st.Node.Reused = b.reusedNode
	open := b.walletOpen
	st.Wallet.Name = b.walletName
	st.Wallet.Address = b.walletAddr
	st.Wallet.Unprotected = b.walletNoPass
	st.Wallet.RestoreHeight = b.restoreHeight
	b.mu.Unlock()

	st.Wallet.Open = open
	st.Wallet.FounderMatch = founderMatch(st.Wallet.Address)
	st.Wallet.Wallets = listWallets(b.walletDir)
	st.Pool = b.pool.State()
	st.Update = b.app.UpdateState()

	if !st.Ready {
		return st, nil
	}

	var info daemonInfo
	if err := rpcCallWithin(b.daemonURL, "get_info", nil, &info, 5*time.Second); err == nil {
		b.mu.Lock()
		b.nodeAnswered = true
		b.mu.Unlock()
		st.Node.Running = true
		st.Node.Height = info.Height
		st.Node.Target = info.TargetHeight
		st.Node.Status = info.Status
		st.Node.Syncing = !info.Synchronized
		st.Node.Busy = info.BusySyncing
		st.Node.Peers = info.OutgoingConnections + info.IncomingConnections
		st.Node.TopHash = info.TopBlockHash
		st.Node.Nettype = info.Nettype
	} else {
		// A daemon that answered before and has gone quiet is not starting:
		// saying "starting" with height 0 leaves a first-time user with nothing
		// to act on.
		b.mu.Lock()
		answered := b.nodeAnswered
		b.mu.Unlock()
		if answered {
			st.Node.Status = "down"
		} else {
			st.Node.Status = "starting"
		}
	}

	var conns struct {
		Connections []connEntry `json:"connections"`
	}
	if err := rpcCallWithin(b.daemonURL, "get_connections", nil, &conns, 5*time.Second); err == nil {
		// The number on screen comes from get_info's own totals. Older daemons
		// do not report them, so fall back to the length of this list.
		if st.Node.Peers == 0 && len(conns.Connections) > 0 {
			st.Node.Peers = len(conns.Connections)
		}
		b.logConnections(conns.Connections)
	}

	var mining struct {
		Active  bool        `json:"active"`
		Speed   json.Number `json:"speed"`
		Threads int         `json:"threads_count"`
	}
	if err := rpcURIWithin(b.daemonRoot(), "/mining_status", map[string]any{}, &mining, 5*time.Second); err == nil {
		st.Node.Mining = mining.Active
		st.Node.Threads = mining.Threads
		if s, err := strconv.ParseFloat(mining.Speed.String(), 64); err == nil && mining.Active {
			st.Node.Hashrate = formatHashrate(s)
		}
	}

	if open {
		var wh struct {
			Height int64 `json:"height"`
		}
		if err := rpcCallWithin(b.walletURL, "get_height", nil, &wh, 4*time.Second); err == nil {
			st.Wallet.Height = wh.Height
		}
		var bal struct {
			Balance         json.Number `json:"balance"`
			UnlockedBalance json.Number `json:"unlocked_balance"`
		}
		if err := rpcCallWithin(b.walletURL, "get_balance", map[string]any{"account_index": 0}, &bal, 4*time.Second); err == nil {
			st.Wallet.Balance = atomicToTEC(bal.Balance.String())
			st.Wallet.Unlocked = atomicToTEC(bal.UnlockedBalance.String())
			st.Wallet.Locked = atomicToTEC(atomicDiff(bal.Balance.String(), bal.UnlockedBalance.String()))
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
		return "", b.friendlyWalletError(err)
	}
	var key struct {
		Key string `json:"key"`
	}
	if err := rpcCall(b.walletURL, "query_key", map[string]any{"key_type": "mnemonic"}, &key); err != nil {
		return "", b.friendlyWalletError(err)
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
	already, was := b.walletOpen, b.walletName
	b.mu.Unlock()
	if already {
		// The interface asks first, and says which wallet it is closing and where its file
		// stays. Here the close is only carried out: the keys file is not touched, so the
		// wallet can be opened again from the same name.
		if err := b.CloseWallet(); err != nil {
			return err
		}
		b.app.logf("closed the open wallet %q before restoring %q; its file stays at %s", was, name, filepath.Join(b.walletDir, was+".keys"))
	}
	if err := rpcCall(b.walletURL, "restore_deterministic_wallet", map[string]any{
		"filename": name, "password": password, "seed": seed,
		"restore_height": 0, "language": "English",
	}, nil); err != nil {
		return b.friendlyWalletError(err)
	}
	b.setWalletOpen(name)
	b.mu.Lock()
	b.restoreHeight = 0
	b.mu.Unlock()
	b.app.logf("wallet %q restored from the recovery words; rescanning the chain from block 0", name)
	b.logWalletIdentity("after restore")
	if err := rpcCall(b.walletURL, "rescan_blockchain", nil, nil); err != nil {
		b.app.logf("rescan after restore failed: %v", err)
	}
	if err := rpcCall(b.walletURL, "refresh", nil, nil); err != nil {
		b.app.logf("first refresh after restore failed: %v", err)
	}
	b.logWalletIdentity("after the first refresh")
	if err := rpcCall(b.walletURL, "auto_refresh", map[string]any{"enable": true, "period": 30}, nil); err != nil {
		b.app.logf("auto refresh could not be enabled: %v", err)
	}
	return nil
}

func (b *realBackend) RescanBlockchain() error {
	if err := b.ensureWalletRPC(); err != nil {
		return err
	}
	b.mu.Lock()
	open := b.walletOpen
	b.mu.Unlock()
	if !open {
		return uiErr("nowallet", "open a wallet first")
	}
	if err := rpcCall(b.walletURL, "rescan_blockchain", nil, nil); err != nil {
		return b.friendlyWalletError(err)
	}
	b.app.logf("full rescan requested: the wallet is rereading the chain from block 0")
	if err := rpcCall(b.walletURL, "refresh", nil, nil); err != nil {
		b.app.logf("refresh after rescan failed: %v", err)
		return b.friendlyWalletError(err)
	}
	var h struct {
		Height int64 `json:"height"`
	}
	if err := rpcCall(b.walletURL, "get_height", nil, &h); err == nil {
		b.app.logf("wallet scan height is now %d", h.Height)
	}
	return nil
}

func (b *realBackend) ReconnectDaemon() error {
	if err := b.ensureWalletRPC(); err != nil {
		return err
	}
	if err := rpcCall(b.walletURL, "refresh", nil, nil); err != nil {
		return fmt.Errorf("the wallet could not reach the node at 127.0.0.1:%d: %w", b.nodeRPCPort, err)
	}
	b.app.logf("the wallet reached the node at 127.0.0.1:%d", b.nodeRPCPort)
	return nil
}

// keysFileNoPassword reads the wallet's keys file and reports whether its
// secret keys are stored unencrypted. monero writes encrypted_secret_keys = 1
// for every wallet it saves itself. A file with that field at 0, or missing it
// (the field defaults to false), holds the keys in plain text, and wallet2 then
// loads it with any password at all and re-encrypts it on the next save
// (wallet2.cpp, load_keys: if (encrypted_secret_keys) decrypt_keys(key)).
func (b *realBackend) keysFileNoPassword(name string) bool {
	raw, err := os.ReadFile(filepath.Join(b.walletDir, name+".keys"))
	if err != nil {
		b.app.logf("could not read %s.keys: %v", name, err)
		return false
	}
	var doc struct {
		Encrypted *int `json:"encrypted_secret_keys"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		b.app.logf("could not read %s.keys as a wallet file: %v", name, err)
		return false
	}
	return doc.Encrypted == nil || *doc.Encrypted == 0
}

func (b *realBackend) OpenWallet(name, password string) error {
	name, err := normalizeWalletName(name)
	if err != nil {
		return err
	}
	if _, statErr := os.Stat(filepath.Join(b.walletDir, name+".keys")); os.IsNotExist(statErr) {
		b.app.logf("no wallet file at %s", filepath.Join(b.walletDir, name+".keys"))
		return uiErr("nowalletfile", "there is no wallet with that name on this PC")
	}
	if err := b.ensureWalletRPC(); err != nil {
		return err
	}
	if err := rpcCall(b.walletURL, "open_wallet", map[string]any{"filename": name, "password": password}, nil); err != nil {
		return b.friendlyWalletError(err)
	}
	b.setWalletOpen(name)
	b.app.logf("wallet %q opened", name)
	noPass := b.keysFileNoPassword(name)
	b.mu.Lock()
	b.walletNoPass = noPass
	b.mu.Unlock()
	if noPass {
		b.app.logf("WARNING: %s.keys stores its secret keys unencrypted (encrypted_secret_keys is 0 or missing), so the wallet has no password and any text opens it", name)
	}
	b.logWalletIdentity("after open")
	if err := rpcCall(b.walletURL, "auto_refresh", map[string]any{"enable": true, "period": 30}, nil); err != nil {
		b.app.logf("auto refresh could not be enabled: %v", err)
	}
	return nil
}

// WalletHasNoPassword reports whether the open wallet's keys file stores its
// secret keys unencrypted, which means any password opens it.
func (b *realBackend) WalletHasNoPassword() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.walletNoPass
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

// WalletFile is the path of the open wallet's keys file, or "" when no wallet is open. The
// interface shows it in the confirmation before a restore closes that wallet.
func (b *realBackend) WalletFile() string {
	b.mu.Lock()
	name, open := b.walletName, b.walletOpen
	b.mu.Unlock()
	if !open || name == "" {
		return ""
	}
	return filepath.Join(b.walletDir, name+".keys")
}

func (b *realBackend) CloseWallet() error {
	b.mu.Lock()
	open := b.walletOpen
	b.mu.Unlock()
	if !open {
		return nil
	}
	// Both miners are logged in with the open wallet's address, so they stop
	// before the address goes away instead of hashing for a closed wallet.
	if b.pool != nil {
		if st := b.pool.State(); st.Running {
			_ = b.pool.Stop()
			b.app.logf("pool mining stopped because the wallet was closed")
		}
	}
	_ = b.StopMining()
	_ = rpcCall(b.walletURL, "store", nil, nil)
	if err := rpcCall(b.walletURL, "close_wallet", nil, nil); err != nil {
		return b.friendlyWalletError(err)
	}
	b.mu.Lock()
	b.walletOpen, b.walletName, b.walletAddr, b.walletNoPass = false, "", "", false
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
		return "", "", b.friendlyWalletError(err)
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
	// Solo mining and pool mining both want the CPU, so only one runs at a time.
	if b.pool != nil {
		if st := b.pool.State(); st.Running {
			_ = b.pool.Stop()
			b.app.logf("pool mining stopped before starting solo mining")
		}
	}
	var info daemonInfo
	if err := rpcCall(b.daemonURL, "get_info", nil, &info); err != nil {
		return uiErr("nodenotready", "the node is still starting, try again in a moment")
	}
	if !info.Synchronized && info.Height < info.TargetHeight {
		b.app.logf("note: the node is not fully synced yet (height %d of %d), mining can still start", info.Height, info.TargetHeight)
	}
	err := rpcURI(b.daemonRoot(), "/start_mining", map[string]any{
		"miner_address":        addr,
		"threads_count":        threads,
		"do_background_mining": false,
		"ignore_battery":       true,
	}, nil)
	if err != nil {
		if mapped := miningRefusal(err, info.OutgoingConnections+info.IncomingConnections); mapped != nil {
			b.app.logf("the node refused to mine: %v", mapped)
			return mapped
		}
		b.app.logf("the node was already mining")
		return nil
	}
	b.app.logf("mining started with %d thread(s) to %s", threads, addr)
	return nil
}

func (b *realBackend) StopMining() error {
	if err := rpcURI(b.daemonRoot(), "/stop_mining", map[string]any{}, nil); err != nil {
		var status *daemonStatusError
		if errors.As(err, &status) && status.Status == "Mining never started" {
			b.app.logf("the node was not mining")
			return nil
		}
		return err
	}
	b.app.logf("mining stopped")
	return nil
}

// StartPoolMining mines in the public pool with xmrig, paying the open wallet's
// address. The node keeps running: the pool needs the chain for nothing, but
// the wallet and the balance do.
func (b *realBackend) StartPoolMining(threads int) error {
	b.mu.Lock()
	addr := b.walletAddr
	b.mu.Unlock()
	if addr == "" {
		return uiErr("nowallet", "open your wallet first: pool mining pays the open wallet's address")
	}
	if b.pool == nil || !b.pool.State().Available {
		return uiErr("nopoolminer", "xmrig was not found in the bin folder, so pool mining is not available in this copy")
	}
	// The node's own miner would compete for the same cores.
	if err := rpcURI(b.daemonRoot(), "/stop_mining", map[string]any{}, nil); err == nil {
		b.app.logf("the node's own mining was stopped before pool mining")
	}
	return b.pool.Start(threads, addr)
}

func (b *realBackend) StopPoolMining() error {
	if b.pool == nil {
		return nil
	}
	return b.pool.Stop()
}

// ---------- shutdown ----------

func (b *realBackend) Shutdown() {
	b.app.logf("shutting down")
	if b.pool != nil {
		_ = b.pool.Stop()
	}
	_ = rpcURI(b.daemonRoot(), "/stop_mining", map[string]any{}, nil)
	b.mu.Lock()
	open := b.walletOpen
	b.mu.Unlock()
	if open {
		_ = rpcCall(b.walletURL, "store", nil, nil)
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

func (b *realBackend) ChangeWalletPassword(oldPassword, newPassword string) error {
	if err := b.ensureWalletRPC(); err != nil {
		return err
	}
	b.mu.Lock()
	open := b.walletOpen
	b.mu.Unlock()
	if !open {
		return uiErr("nowallet", "open a wallet first")
	}
	if err := checkPassword(newPassword); err != nil {
		return err
	}
	if err := rpcCall(b.walletURL, "change_wallet_password", map[string]any{
		"old_password": oldPassword, "new_password": newPassword,
	}, nil); err != nil {
		return b.friendlyWalletError(err)
	}
	b.app.logf("the wallet password was changed")
	return nil
}

func (b *realBackend) friendlyWalletError(err error) error {
	msg := err.Error()
	low := strings.ToLower(msg)
	if b != nil && b.app != nil {
		b.app.logf("the wallet service said: %s", msg)
	}
	switch {
	case strings.Contains(low, "genesis") || strings.Contains(low, "different chain") ||
		strings.Contains(low, "chain mismatch") || strings.Contains(low, "not the same chain"):
		return uiErr("chain", "this wallet belongs to a different chain: its genesis block is not this chain's. Restore it from its 25 recovery words")
	case strings.Contains(low, "invalid password") || strings.Contains(low, "wrong password"):
		return uiErr("wrongpass", "wrong password")
	case strings.Contains(low, "wallet already exists") || strings.Contains(low, "file exists"):
		return uiErr("walletexists", "a wallet with that name already exists, choose another name")
	case strings.Contains(low, "failed to open wallet"):
		return uiErr("walletfail", "the wallet file could not be opened; the exact reason is in the activity log")
	case strings.Contains(low, "not enough money") || strings.Contains(low, "not enough unlocked"):
		return uiErr("funds", "not enough spendable balance. Coins mined need 60 confirmations before they can be spent")
	case strings.Contains(low, "failed to connect"):
		return uiErr("nodenotready", "the node is not reachable yet, wait for it to start")
	}
	return err
}
