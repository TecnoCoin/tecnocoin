package main

import (
	"os"
	"testing"
	"time"
)

// TestPoolMinerLive starts the real xmrig with the exact arguments the program
// uses and waits for the pool to send work. It only runs when TEC_XMRIG points
// at an xmrig binary, because it needs the network.
func TestPoolMinerLive(t *testing.T) {
	exe := os.Getenv("TEC_XMRIG")
	if exe == "" {
		t.Skip("set TEC_XMRIG=/path/to/xmrig to run the live pool test")
	}
	addr := os.Getenv("TEC_ADDR")
	if addr == "" {
		t.Fatal("set TEC_ADDR to a TEC address")
	}
	p := newPoolMiner(&App{}, defaultPoolURL, exe)
	if err := p.Start(1, addr); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer p.Stop()

	start := time.Now()
	deadline := time.Now().Add(100 * time.Second)
	for time.Now().Before(deadline) {
		st := p.State()
		if st.Hashrate != "" && st.LastError == "" {
			t.Logf("hashrate %s after %s: %+v", st.Hashrate, time.Since(start).Round(time.Second), st)
			return
		}
		time.Sleep(3 * time.Second)
	}
	t.Fatalf("no hashrate from the pool within 100s: %+v", p.State())
}
