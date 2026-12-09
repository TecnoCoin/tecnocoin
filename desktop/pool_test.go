package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestPoolPollReadsXmrigSummary(t *testing.T) {
	body := `{
	  "uptime": 95,
	  "hashrate": {"total": [47.5, 44.0, 0.0], "highest": 50.0},
	  "results": {"diff_current": 30000, "shares_good": 2, "shares_total": 3, "error_log": []},
	  "connection": {"pool": "tecnocoin.duckdns.org:3333", "uptime": 80, "failures": 0}
	}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/1/summary" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(body))
	}))
	defer srv.Close()

	p := newPoolMiner(&App{}, "tecnocoin.duckdns.org:3333", "/nonexistent/xmrig")
	p.mu.Lock()
	p.running = true
	p.threads = 1
	p.started = time.Now()
	p.apiURL = srv.URL + "/1/summary"
	p.mu.Unlock()

	p.pollOnce(srv.Client())
	st := p.State()
	if st.Hashrate == "" {
		t.Error("the hashrate from xmrig's API was not read")
	}
	if st.Accepted != 2 || st.Rejected != 1 {
		t.Errorf("shares: got %d accepted / %d rejected, want 2/1", st.Accepted, st.Rejected)
	}
	if st.LastError != "" {
		t.Errorf("unexpected error: %s", st.LastError)
	}
}

func TestPoolStateWhenNothingRuns(t *testing.T) {
	var p *poolMiner
	if st := p.State(); st.Running || st.Available {
		t.Errorf("a nil miner should report nothing: %+v", st)
	}
	if err := p.Stop(); err != nil {
		t.Errorf("Stop on a nil miner: %v", err)
	}
}

func TestShortDuration(t *testing.T) {
	cases := map[time.Duration]string{
		5 * time.Second:             "5s",
		72 * time.Second:            "1m12s",
		2*time.Hour + 3*time.Minute: "2h03m",
	}
	for d, want := range cases {
		if got := shortDuration(d); got != want {
			t.Errorf("shortDuration(%v)=%q want %q", d, got, want)
		}
	}
}
