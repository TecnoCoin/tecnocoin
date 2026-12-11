// TecnoCoin Desktop: a beginner-friendly local wallet and miner for Windows.
//
// It runs entirely on the user's PC: it starts tecnocoind and tecnocoin-wallet-rpc as child
// processes, serves its own user interface on 127.0.0.1 only, and never contacts any other
// server. There is no telemetry, no update check and no account.
package main

import (
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"syscall"
	"time"
)

//go:embed web
var webFS embed.FS

const (
	defaultPeer   = "51.21.44.144:22580" // TecnoCoin seed node
	daemonRPCPort = 22581
	walletRPCPort = 22590
)

// nativeMode is set once the interface choice is known, so fatal() knows
// whether it can show a message box instead of dying silently.
var nativeMode bool

func main() {
	defer func() {
		if r := recover(); r != nil {
			stack := debug.Stack()
			slog.Crash(r, stack)
			fatalBox(fmt.Sprintf("TecnoCoin could not start:\n\n%v\n\nThe details were written to:\n%s", r, slog.Path()))
			os.Exit(1)
		}
	}()
	appMain()
}

func appMain() {
	var (
		demo      = flag.Bool("demo", false, "run with a simulated node and wallet (no binaries needed)")
		selftest  = flag.Bool("selftest", false, "run automated checks against stub servers and exit")
		addr      = flag.String("listen", "127.0.0.1:8899", "local address to serve the interface on")
		dataDir   = flag.String("data", "", "data folder (default: <exe folder>\\data)")
		peer      = flag.String("peer", defaultPeer, "seed node to connect to")
		noBrowser = flag.Bool("no-browser", false, "do not open the browser")
		uiMode    = flag.String("ui", defaultUI(), "interface to use: native (a real window) or browser")
		crashTest = flag.Bool("crash-test", false, "internal: check that the crash handler works, then exit")
		poolURL   = flag.String("pool", defaultPoolURL, "mining pool for the pool button (host:port)")
		applyDir  = flag.String("apply-update", "", "internal: install a staged update into this folder, then start the program there")
		updLog    = flag.String("update-log", "", "internal: where the updater writes its log")
	)
	flag.Parse()

	// The updater runs as the new program, after the old one has exited.
	if *applyDir != "" {
		applyUpdate(*applyDir, *updLog)
		return
	}

	dir, err := resolveDataDir(*dataDir)
	usedFallback := false
	if err != nil && *uiMode == "native" {
		// A native build must never exit silently: with no console, a failed
		// folder would look like the program does nothing at all.
		if alt, aerr := fallbackDataDir(); aerr == nil {
			dir, err, usedFallback = alt, nil, true
		}
	}
	if err != nil {
		fatal("cannot create the data folder: %v. Unpack the program into a folder you can write to, such as your home folder, and start it again", err)
	}

	if *selftest {
		if err := runSelfTest(); err != nil {
			fmt.Println("SELFTEST FAILED:", err)
			os.Exit(1)
		}
		fmt.Println("SELFTEST PASSED")
		return
	}

	slog.SetDir(dir)
	slog.Stage("start: data folder resolved: %s", dir)
	// A finished update leaves its staged copy behind; nothing runs from it now.
	cleanUpdateDir(dir)
	if *crashTest {
		panic("crash handler test: this panic is intentional")
	}

	app := &App{dataDir: dir, peer: *peer, pool: *poolURL, demo: *demo, token: randomToken()}
	app.deferNodeStart = *uiMode == "native" && runtime.GOOS == "windows"
	app.logf("TecnoCoin Desktop starting (data folder: %s)", dir)
	if usedFallback {
		app.logf("the folder next to the program could not be used; the data folder is now %s", dir)
		slog.Stage("data folder: the folder next to the program was unusable, using %s", dir)
	}

	var backend Backend
	if *demo {
		backend = newDemoBackend(app)
		app.logf("DEMO MODE: no node or wallet process is started, all values are simulated")
	} else {
		real, err := newRealBackend(app)
		if err != nil {
			app.logf("ERROR: %v", err)
			// Still serve the interface so the user sees a clear explanation instead of nothing.
		}
		backend = real
	}
	app.backend = backend
	if backend == nil {
		slog.Stage("backend: none (the node and wallet files were not found)")
	} else {
		slog.Stage("backend: created")
	}

	// Native window: the real Win32 interface, no browser and no HTTP server.
	if *uiMode == "native" {
		if runtime.GOOS != "windows" {
			app.logf("the native window is only available on Windows; using the browser interface instead")
		} else {
			nativeMode = true
			app.logf("opening the native window")
			slog.Stage("native window: constructing")
			runNativeUI(app, backend)
			slog.Stage("native window: closed, shutting down")
			if backend != nil {
				backend.Shutdown()
			}
			return
		}
	}

	ln, err := net.Listen("tcp", *addr)
	if err != nil && *addr != "127.0.0.1:0" {
		// The usual address is busy (often a second copy of the program); take any free port.
		app.logf("the usual address %s is busy (%v), using a free port", *addr, err)
		ln, err = net.Listen("tcp", "127.0.0.1:0")
	}
	if err != nil {
		fatal("cannot open the local interface port: %v", err)
	}
	url := "http://" + ln.Addr().String() + "/"
	app.logf("Interface ready at %s", url)

	app.lastPoll = time.Now()

	sigc := make(chan os.Signal, 1)
	signal.Notify(sigc, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigc
		app.logf("closing (signal)")
		if backend != nil {
			backend.Shutdown()
		}
		os.Exit(0)
	}()

	srv := &http.Server{Handler: app.routes(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			app.logf("server stopped: %v", err)
		}
	}()

	if backend != nil {
		go app.watchIdle(6*time.Minute, backend.Shutdown)
	}

	if !*noBrowser {
		openBrowser(url)
	}
	if backend != nil {
		app.logf("interface: %s  (stop everything with the button inside the page)", url)
	}
	// Block forever; the window stays open so the child processes stay alive.
	select {}
}

// fallbackDataDir is used when the folder next to the program is not writable,
// so the window can still open and say what happened.
func fallbackDataDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, "TecnoCoin")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}

func defaultUI() string {
	if runtime.GOOS == "windows" {
		return "native"
	}
	return "browser"
}

func resolveDataDir(flagVal string) (string, error) {
	dir := flagVal
	if dir == "" {
		exe, err := os.Executable()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(filepath.Dir(exe), "data")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(abs, 0o700); err != nil {
		return "", err
	}
	return abs, nil
}

func randomToken() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

func openBrowser(url string) {
	if runtime.GOOS == "windows" {
		openBrowserWindows(url)
		return
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err != nil {
		log.Printf("could not open a browser automatically: %v", err)
		log.Printf("open this address in your browser: %s", url)
		return
	}
	go func() {
		if err := cmd.Wait(); err != nil {
			log.Printf("could not open a browser automatically; open this address in your browser: %s", url)
		}
	}()
}

// openBrowserWindows opens the interface in its own window (Edge or Chrome app mode),
// falling back to the default browser when neither is found or startable.
func openBrowserWindows(url string) {
	candidates := []string{
		"msedge.exe",
		`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`,
		`C:\Program Files\Microsoft\Edge\Application\msedge.exe`,
		"chrome.exe",
		`C:\Program Files\Google\Chrome\Application\chrome.exe`,
		`C:\Program Files (x86)\Google\Chrome\Application\chrome.exe`,
	}
	for _, c := range candidates {
		p, err := exec.LookPath(c)
		if err != nil {
			continue
		}
		if err := exec.Command(p, "--app="+url).Start(); err == nil {
			return
		}
	}
	if err := exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start(); err != nil {
		log.Printf("could not open the browser automatically: %v", err)
	}
}

func fatal(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	fmt.Fprintln(os.Stderr, msg)
	slog.Stage("FATAL: %s", msg)
	if nativeMode {
		// No console in a windowsgui build: a box is the only way to be seen.
		fatalBox(msg)
	}
	os.Exit(1)
}

// ---------- App: shared state, logging and HTTP routes ----------

type App struct {
	dataDir        string
	deferNodeStart bool
	peer           string
	pool           string
	demo           bool
	token          string
	backend        Backend

	logMu    sync.Mutex
	logLines []string

	pollMu   sync.Mutex
	lastPoll time.Time

	updMu sync.Mutex
	upd   UpdateState
}

// watchIdle stops the program when the interface has not been polled for a while, which is what
// happens when the user simply closes the browser tab: the node should not keep running silently.
func (a *App) watchIdle(limit time.Duration, stop func()) {
	for {
		time.Sleep(20 * time.Second)
		a.pollMu.Lock()
		last := a.lastPoll
		a.pollMu.Unlock()
		if time.Since(last) > limit {
			a.logf("the interface was closed, stopping the node and the wallet")
			stop()
			os.Exit(0)
		}
	}
}

func (a *App) touchPoll() {
	a.pollMu.Lock()
	a.lastPoll = time.Now()
	a.pollMu.Unlock()
}

func (a *App) logf(format string, args ...any) {
	line := time.Now().Format("15:04:05") + "  " + fmt.Sprintf(format, args...)
	a.logMu.Lock()
	a.logLines = append(a.logLines, line)
	if len(a.logLines) > 400 {
		a.logLines = a.logLines[len(a.logLines)-400:]
	}
	a.logMu.Unlock()
	log.Print(line)
}

// clearLog empties the activity log (the window's Clear button).
func (a *App) clearLog() {
	a.logMu.Lock()
	a.logLines = nil
	a.logMu.Unlock()
}

func (a *App) Log() []string {
	a.logMu.Lock()
	defer a.logMu.Unlock()
	out := make([]string, len(a.logLines))
	copy(out, a.logLines)
	return out
}

func (a *App) routes() http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(webFS, "web")
	mux.Handle("/static/", http.StripPrefix("/static/", http.FileServer(http.FS(static))))

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		page, err := fs.ReadFile(webFS, "web/index.html")
		if err != nil {
			http.Error(w, "interface files are missing", 500)
			return
		}
		body := strings.ReplaceAll(string(page), "__TOKEN__", a.token)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write([]byte(body))
	})

	mux.HandleFunc("/api/state", a.guard(func(w http.ResponseWriter, r *http.Request) {
		a.touchPoll()
		st, err := a.backend.State()
		if err != nil {
			writeErr(w, 500, err)
			return
		}
		st.Log = a.Log()
		st.Demo = a.demo
		writeJSON(w, 200, st)
	}))

	mux.HandleFunc("/api/wallet/create", a.guard(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Name     string `json:"name"`
			Password string `json:"password"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, 400, uiErr("badrequest", "bad request"))
			return
		}
		seed, err := a.backend.CreateWallet(req.Name, req.Password)
		if err != nil {
			writeErr(w, 400, err)
			return
		}
		writeJSON(w, 200, map[string]any{"seed": seed})
	}))

	mux.HandleFunc("/api/wallet/open", a.guard(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Name     string `json:"name"`
			Password string `json:"password"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, 400, uiErr("badrequest", "bad request"))
			return
		}
		if err := a.backend.OpenWallet(req.Name, req.Password); err != nil {
			writeErr(w, 400, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	}))

	mux.HandleFunc("/api/wallet/restore", a.guard(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Name     string `json:"name"`
			Password string `json:"password"`
			Seed     string `json:"seed"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, 400, uiErr("badrequest", "bad request"))
			return
		}
		if err := a.backend.RestoreWallet(req.Name, req.Password, req.Seed); err != nil {
			writeErr(w, 400, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	}))

	mux.HandleFunc("/api/wallet/close", a.guard(func(w http.ResponseWriter, r *http.Request) {
		if err := a.backend.CloseWallet(); err != nil {
			writeErr(w, 400, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	}))

	mux.HandleFunc("/api/wallet/change-password", a.guard(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			OldPassword string `json:"old_password"`
			NewPassword string `json:"new_password"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, 400, uiErr("badrequest", "bad request"))
			return
		}
		if err := a.backend.ChangeWalletPassword(req.OldPassword, req.NewPassword); err != nil {
			writeErr(w, 400, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	}))

	mux.HandleFunc("/api/send", a.guard(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Address string `json:"address"`
			Amount  string `json:"amount"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, 400, uiErr("badrequest", "bad request"))
			return
		}
		txid, fee, err := a.backend.Send(req.Address, req.Amount)
		if err != nil {
			writeErr(w, 400, err)
			return
		}
		writeJSON(w, 200, map[string]any{"txid": txid, "fee": fee})
	}))

	mux.HandleFunc("/api/mining/start", a.guard(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Threads int `json:"threads"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, 400, uiErr("badrequest", "bad request"))
			return
		}
		if err := a.backend.StartMining(req.Threads); err != nil {
			writeErr(w, 400, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	}))

	mux.HandleFunc("/api/mining/stop", a.guard(func(w http.ResponseWriter, r *http.Request) {
		if err := a.backend.StopMining(); err != nil {
			writeErr(w, 400, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	}))

	mux.HandleFunc("/api/pool/start", a.guard(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Threads int `json:"threads"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, 400, uiErr("badrequest", "bad request"))
			return
		}
		if err := a.backend.StartPoolMining(req.Threads); err != nil {
			writeErr(w, 400, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	}))

	mux.HandleFunc("/api/pool/stop", a.guard(func(w http.ResponseWriter, r *http.Request) {
		if err := a.backend.StopPoolMining(); err != nil {
			writeErr(w, 400, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	}))

	// The Update button: check the site, verify, install and restart. The
	// answer usually never arrives because the program restarts.
	mux.HandleFunc("/api/update", a.guard(func(w http.ResponseWriter, r *http.Request) {
		if err := a.UpdateNow(); err != nil {
			writeErr(w, 400, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "state": a.UpdateState()})
	}))

	mux.HandleFunc("/api/shutdown", a.guard(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"ok": true})
		graceful := r.URL.Query().Get("graceful") == "1"
		go func() {
			if graceful {
				// The page went away. Stop the miner now, so nothing keeps hashing after the
				// window is gone, then wait a few seconds: a page that was only reloading polls
				// again in that time, and this shutdown is called off.
				_ = a.backend.StopPoolMining()
				a.touchPoll()
				time.Sleep(15 * time.Second)
				a.pollMu.Lock()
				idle := time.Since(a.lastPoll)
				a.pollMu.Unlock()
				if idle < 10*time.Second {
					a.logf("the interface came back, not shutting down")
					return
				}
			} else {
				time.Sleep(300 * time.Millisecond)
			}
			a.backend.Shutdown()
			os.Exit(0)
		}()
	}))

	return mux
}

// guard rejects requests that do not carry the page token, so another program on the same PC
// cannot drive the wallet through this interface.
func (a *App) guard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.Header.Get("X-App-Token") != a.token {
			writeJSON(w, 403, map[string]any{"error": "forbidden"})
			return
		}
		if r.Method != http.MethodPost && r.Method != http.MethodGet {
			http.Error(w, "method not allowed", 405)
			return
		}
		next(w, r)
	}
}

// writeErr answers with the English message plus the code the interface translates.
func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]any{"error": err.Error(), "code": errorCode(err)})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}
