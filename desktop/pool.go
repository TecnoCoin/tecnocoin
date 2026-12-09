package main

// Pool mining.
//
// The node can only mine on its own (solo). To mine in the TecnoCoin pool the
// program runs xmrig, the standard RandomX miner, pointed at the pool with the
// open wallet's address as the login. Progress is read from xmrig's own local
// API (127.0.0.1), because its console output is block-buffered when it is not
// attached to a terminal and would reach us minutes late.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// defaultPoolURL is the public TecnoCoin pool: xmrig-style login, the miner's
// TEC address as the user name, no TLS, no fee.
const defaultPoolURL = "tecnocoin.duckdns.org:3333"

// PoolState is what the interface shows about the pool miner.
type PoolState struct {
	Available bool   `json:"available"`
	Running   bool   `json:"running"`
	URL       string `json:"url"`
	Threads   int    `json:"threads"`
	Hashrate  string `json:"hashrate"`
	Accepted  int    `json:"accepted"`
	Rejected  int    `json:"rejected"`
	Uptime    string `json:"uptime,omitempty"`
	LastError string `json:"last_error,omitempty"`
}

type poolMiner struct {
	app *App
	url string
	exe string

	mu       sync.Mutex
	cmd      *exec.Cmd
	running  bool
	threads  int
	hash     float64
	accepted int
	rejected int
	lastErr  string
	connected string
	started  time.Time
	apiURL   string
	stopPoll chan struct{}
}

func newPoolMiner(app *App, url, exe string) *poolMiner {
	if strings.TrimSpace(url) == "" {
		url = defaultPoolURL
	}
	return &poolMiner{app: app, url: url, exe: exe}
}

// State is a copy of everything the screen needs, safe to call while mining.
func (p *poolMiner) State() PoolState {
	if p == nil {
		return PoolState{}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	st := PoolState{
		Available: p.exe != "",
		Running:   p.running,
		URL:       p.url,
		Threads:   p.threads,
		Accepted:  p.accepted,
		Rejected:  p.rejected,
		LastError: p.lastErr,
	}
	if p.running {
		if p.hash > 0 {
			st.Hashrate = formatHashrate(p.hash)
		}
		if !p.started.IsZero() {
			st.Uptime = shortDuration(time.Since(p.started))
		}
	}
	return st
}

// freePort asks the system for a port xmrig's local API can listen on.
func freePort() int {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 3357
	}
	defer l.Close()
	if a, ok := l.Addr().(*net.TCPAddr); ok {
		return a.Port
	}
	return 3357
}

// Start launches xmrig against the pool. The caller has already checked that a
// wallet is open, because the address is the pool login.
func (p *poolMiner) Start(threads int, address string) error {
	if p == nil {
		return uiErr("nopoolminer", "pool mining is not available in this copy")
	}
	if threads < 1 {
		threads = 1
	}
	if threads > 64 {
		threads = 64
	}
	p.mu.Lock()
	if p.running {
		p.mu.Unlock()
		return nil
	}
	if p.exe == "" {
		p.mu.Unlock()
		return uiErr("nopoolminer", "xmrig.exe was not found in the bin folder, so pool mining is not available in this copy")
	}
	port := freePort()
	// xmrig takes these in --name=value form; the space form is not read for
	// every option, and a silently ignored --http-port would leave the screen
	// with no progress at all.
	args := []string{
		"--algo=rx/0",
		"--url=" + p.url,
		"--user=" + address + ".tecnocoin",
		"--pass=x",
		"--threads=" + strconv.Itoa(threads),
		"--no-color",
		"--print-time=10",
		"--http-host=127.0.0.1",
		"--http-port=" + strconv.Itoa(port),
	}
	cmd := exec.Command(p.exe, args...)
	pr, pw, err := os.Pipe()
	if err != nil {
		p.mu.Unlock()
		return err
	}
	cmd.Stdout, cmd.Stderr = pw, pw
	hideWindow(cmd)
	if err := cmd.Start(); err != nil {
		pw.Close()
		pr.Close()
		p.mu.Unlock()
		p.app.logf("pool: cannot start %s: %v", p.exe, err)
		return uiErr("nopoolminer", "the pool miner could not be started: "+err.Error())
	}
	pw.Close()
	p.cmd = cmd
	p.running = true
	p.threads = threads
	p.hash = 0
	p.accepted = 0
	p.rejected = 0
	p.lastErr = ""
	p.connected = ""
	p.started = time.Now()
	p.apiURL = fmt.Sprintf("http://127.0.0.1:%d/1/summary", port)
	p.stopPoll = make(chan struct{})
	stopPoll := p.stopPoll
	p.mu.Unlock()

	p.app.logf("pool: xmrig started (pid %d) on %s with %d thread(s) to %s", cmd.Process.Pid, p.url, threads, address)
	go p.read(pr)
	go p.poll(stopPoll)
	return nil
}

// poll reads xmrig's local API while the miner runs.
func (p *poolMiner) poll(stop chan struct{}) {
	client := &http.Client{Timeout: 2 * time.Second}
	t := time.NewTicker(3 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			p.pollOnce(client)
		}
	}
}

func (p *poolMiner) pollOnce(client *http.Client) {
	p.mu.Lock()
	api := p.apiURL
	running := p.running
	p.mu.Unlock()
	if !running || api == "" {
		return
	}
	resp, err := client.Get(api)
	if err != nil {
		return // xmrig is still starting, or already gone
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return
	}
	var sum struct {
		Uptime   int `json:"uptime"`
		Hashrate struct {
			Total []float64 `json:"total"`
		} `json:"hashrate"`
		Results struct {
			SharesGood  int `json:"shares_good"`
			SharesTotal int `json:"shares_total"`
			ErrorLog    []struct {
				Message string `json:"error_text"`
			} `json:"error_log"`
		} `json:"results"`
		Connection struct {
			Pool     string `json:"pool"`
			Failures int    `json:"failures"`
		} `json:"connection"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&sum); err != nil {
		return
	}
	hash := 0.0
	if len(sum.Hashrate.Total) > 0 {
		hash = sum.Hashrate.Total[0]
	}
	good := sum.Results.SharesGood
	total := sum.Results.SharesTotal
	if total < good {
		total = good
	}
	bad := total - good

	p.mu.Lock()
	p.hash = hash
	prevGood := p.accepted
	p.accepted, p.rejected = good, bad
	prevConn := p.connected
	if sum.Connection.Pool != "" {
		p.connected = sum.Connection.Pool
		p.lastErr = ""
	}
	var errText string
	if len(sum.Results.ErrorLog) > 0 {
		errText = strings.TrimSpace(sum.Results.ErrorLog[len(sum.Results.ErrorLog)-1].Message)
	}
	if errText != "" {
		p.lastErr = errText
	}
	p.mu.Unlock()

	if prevConn == "" && sum.Connection.Pool != "" {
		p.app.logf("pool: connected to %s", sum.Connection.Pool)
	}
	if good != prevGood && good > 0 {
		p.app.logf("pool: share accepted (%d accepted, %d rejected)", good, bad)
	}
}

// read consumes xmrig's output until the process ends. It is only used for the
// exit and for lines xmrig writes before its API is up.
func (p *poolMiner) read(r io.ReadCloser) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 256*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		low := strings.ToLower(line)
		if strings.Contains(low, "connect error") || strings.Contains(low, "pool connect failed") ||
			strings.Contains(low, "failed to connect") || strings.Contains(low, "login error") ||
			strings.Contains(low, "invalid user") || strings.Contains(low, "no active pools") ||
			strings.Contains(low, "dns error") {
			if i := strings.Index(line, "]"); i >= 0 && i+1 < len(line) {
				line = strings.TrimSpace(line[i+1:])
			}
			p.mu.Lock()
			p.lastErr = line
			p.mu.Unlock()
			p.app.logf("pool: %s", line)
		}
	}
	_ = r.Close()

	p.mu.Lock()
	cmd := p.cmd
	wasRunning := p.running
	p.running = false
	p.cmd = nil
	p.hash = 0
	p.connected = ""
	stop := p.stopPoll
	p.stopPoll = nil
	p.mu.Unlock()
	if stop != nil {
		close(stop)
	}
	if wasRunning && cmd != nil {
		err := cmd.Wait()
		if err != nil {
			p.app.logf("pool: the miner stopped (%v)", err)
		} else {
			p.app.logf("pool: the miner stopped")
		}
	}
}

// Stop ends the miner. It is safe to call when nothing is running.
func (p *poolMiner) Stop() error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	cmd := p.cmd
	running := p.running
	p.mu.Unlock()
	if !running || cmd == nil || cmd.Process == nil {
		return nil
	}
	_ = cmd.Process.Kill()
	for i := 0; i < 50; i++ {
		p.mu.Lock()
		still := p.running
		p.mu.Unlock()
		if !still {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	p.app.logf("pool: mining stopped")
	return nil
}

// shortDuration renders an uptime the way the screen shows it: 3m12s.
func shortDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	d = d.Round(time.Second)
	h := int(d / time.Hour)
	m := int(d/time.Minute) % 60
	s := int(d/time.Second) % 60
	switch {
	case h > 0:
		return fmt.Sprintf("%dh%02dm", h, m)
	case m > 0:
		return fmt.Sprintf("%dm%02ds", m, s)
	default:
		return fmt.Sprintf("%ds", s)
	}
}
