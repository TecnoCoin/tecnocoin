package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing/fstest"
)

// runSelfTest exercises the wallet logic against stub daemon and wallet services. It runs
// without any TecnoCoin binary, so it works in CI on a bare Windows runner.
func runSelfTest() error {
	checks := 0
	fail := func(format string, args ...any) error {
		return fmt.Errorf(format, args...)
	}

	// 1. amounts
	if got, err := tecToAtomic("1.5"); err != nil || got != "150000000000" {
		return fail("tecToAtomic(1.5) = %q, %v", got, err)
	}
	if got, err := tecToAtomic("950000"); err != nil || got != "95000000000000000" {
		return fail("tecToAtomic(950000) = %q, %v", got, err)
	}
	if _, err := tecToAtomic("1.123456789012"); err == nil {
		return fail("tecToAtomic accepted 12 decimals")
	}
	if _, err := tecToAtomic("0"); err == nil {
		return fail("tecToAtomic accepted zero")
	}
	if got := atomicToTEC("95000000000000000"); got != "950000" {
		return fail("atomicToTEC(95000000000000000) = %q", got)
	}
	if got := atomicToTEC("150000000000"); got != "1.5" {
		return fail("atomicToTEC(150000000000) = %q", got)
	}
	if got := atomicToTEC("1"); got != "0.00000000001" {
		return fail("atomicToTEC(1) = %q", got)
	}
	checks += 6

	// 2. stub services
	type call struct {
		Method string
		Params map[string]any
	}
	var calls []call
	var lastTransfer map[string]any

	walletStub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		json.Unmarshal(body, &req)
		calls = append(calls, call{req.Method, req.Params})
		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "get_version":
			fmt.Fprint(w, `{"jsonrpc":"2.0","id":"0","result":{"version":196608}}`)
		case "create_wallet", "restore_wallet", "open_wallet", "close_wallet", "store_wallet", "auto_refresh":
			fmt.Fprint(w, `{"jsonrpc":"2.0","id":"0","result":{}}`)
		case "query_key":
			fmt.Fprint(w, `{"jsonrpc":"2.0","id":"0","result":{"key":"one two three four five six seven eight nine ten eleven twelve thirteen fourteen fifteen sixteen seventeen eighteen nineteen twenty twentyone twentytwo twentythree twentyfour twentyfive"}}`)
		case "get_address":
			fmt.Fprint(w, `{"jsonrpc":"2.0","id":"0","result":{"address":"`+demoAddress+`"}}`)
		case "get_balance":
			fmt.Fprint(w, `{"jsonrpc":"2.0","id":"0","result":{"balance":95000000000000000,"unlocked_balance":120000000000}}`)
		case "transfer":
			lastTransfer = req.Params
			fmt.Fprint(w, `{"jsonrpc":"2.0","id":"0","result":{"tx_hash":"deadbeef","fee":120000000,"amount":150000000000}}`)
		default:
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":"0","error":{"code":-1,"message":"unexpected method %s"}}`, req.Method)
		}
	}))
	defer walletStub.Close()

	var startedThreads float64
	var startedAddress string
	daemonStub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		json.Unmarshal(body, &req)
		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "get_info":
			fmt.Fprint(w, `{"jsonrpc":"2.0","id":"0","result":{"height":18640,"target_height":18640,"status":"OK","synchronized":true}}`)
		case "get_connections":
			fmt.Fprint(w, `{"jsonrpc":"2.0","id":"0","result":{"connections":[{},{}]}}`)
		case "mining_status":
			fmt.Fprint(w, `{"jsonrpc":"2.0","id":"0","result":{"active":false,"speed":0,"threads_count":0}}`)
		case "start_mining":
			if req.Params != nil {
				startedThreads, _ = req.Params["threads_count"].(float64)
				startedAddress, _ = req.Params["miner_address"].(string)
			}
			fmt.Fprint(w, `{"jsonrpc":"2.0","id":"0","result":{}}`)
		case "stop_mining", "stop_daemon":
			fmt.Fprint(w, `{"jsonrpc":"2.0","id":"0","result":{}}`)
		default:
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":"0","error":{"code":-1,"message":"unexpected method %s"}}`, req.Method)
		}
	}))
	defer daemonStub.Close()

	app := &App{dataDir: "/tmp/tecdesk-selftest", peer: defaultPeer, token: "selftest-token"}
	b := &realBackend{
		app:         app,
		walletURL:   walletStub.URL,
		daemonURL:   daemonStub.URL,
		nodeExe:     "stub",
		walletExe:   "stub",
		noProcesses: true,
	}
	app.backend = b

	// 3. create wallet returns the 25 words
	seed, err := b.CreateWallet("alice", "correct horse battery")
	if err != nil {
		return fail("CreateWallet: %v", err)
	}
	if len(strings.Fields(seed)) != 25 {
		return fail("seed has %d words", len(strings.Fields(seed)))
	}
	checks++

	// 3b. restoring from the 25 words
	if err := b.CloseWallet(); err != nil {
		return fail("CloseWallet: %v", err)
	}
	if err := b.RestoreWallet("bob", "correct horse battery", strings.Repeat("word ", 24)+"word"); err != nil {
		return fail("RestoreWallet: %v", err)
	}
	if err := b.RestoreWallet("bob2", "correct horse battery", "too few words"); err == nil {
		return fail("RestoreWallet accepted a 3-word phrase")
	}
	checks++

	// 4. state formats a large balance without losing precision
	st, err := b.State()
	if err != nil {
		return fail("State: %v", err)
	}
	if st.Wallet.Balance != "950000" {
		return fail("balance = %q, want 950000", st.Wallet.Balance)
	}
	if st.Wallet.Unlocked != "1.2" {
		return fail("unlocked = %q, want 1.2", st.Wallet.Unlocked)
	}
	if st.Node.Peers != 2 || st.Node.Height != 18640 {
		return fail("node state wrong: %+v", st.Node)
	}
	checks += 4

	// 5. send builds a numeric amount, not a string
	txid, fee, err := b.Send(demoAddress, "1.5")
	if err != nil {
		return fail("Send: %v", err)
	}
	if txid != "deadbeef" || fee != "0.0012" {
		return fail("Send returned %q %q", txid, fee)
	}
	dests, _ := lastTransfer["destinations"].([]any)
	if len(dests) != 1 {
		return fail("transfer destinations = %v", lastTransfer["destinations"])
	}
	first, _ := dests[0].(map[string]any)
	if amt, ok := first["amount"].(float64); !ok || amt != 150000000000 {
		return fail("transfer amount was %v (%T), want the number 150000000000", first["amount"], first["amount"])
	}
	checks += 2

	// 6. address validation and mining
	if _, _, err := b.Send("not-an-address", "1"); err == nil {
		return fail("Send accepted an invalid address")
	}
	if err := b.StartMining(2); err != nil {
		return fail("StartMining: %v", err)
	}
	if startedThreads != 2 || startedAddress != demoAddress {
		return fail("start_mining got threads=%v address=%q", startedThreads, startedAddress)
	}
	if err := b.StopMining(); err != nil {
		return fail("StopMining: %v", err)
	}
	checks += 2

	// 7. the HTTP layer rejects a POST without the page token
	mux := app.routes()
	req := httptest.NewRequest("POST", "/api/mining/start", strings.NewReader(`{"threads":1}`))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != 403 {
		return fail("POST without token returned %d, want 403", rec.Code)
	}
	req = httptest.NewRequest("POST", "/api/mining/start", strings.NewReader(`{"threads":1}`))
	req.Header.Set("X-App-Token", "selftest-token")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != 200 {
		return fail("POST with token returned %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	checks += 2

	// 8. state endpoint answers with JSON
	req = httptest.NewRequest("GET", "/api/state", nil)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"node"`) {
		return fail("GET /api/state returned %d: %s", rec.Code, rec.Body.String())
	}
	checks++

	_ = fstest.MapFS{}
	fmt.Printf("self test: %d checks passed\n", checks)
	return nil
}
