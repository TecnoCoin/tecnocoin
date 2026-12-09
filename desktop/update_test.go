package main

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

func signedManifest(priv ed25519.PrivateKey, m updateManifest) updateManifest {
	m.Sig = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, m.payload()))
	return m
}

func TestVersionNewer(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"v18", "v17", true},
		{"v17", "v18", false},
		{"v17", "v17", false},
		{"1.0.0.18", "1.0.0.9", true},
		{"v18", "17", true},
		{"", "v1", false},
	}
	for _, c := range cases {
		if got := versionNewer(c.a, c.b); got != c.want {
			t.Errorf("versionNewer(%q,%q)=%v want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestManifestVerify(t *testing.T) {
	pub, priv := testKey(t)
	oldKey := updatePublicKeyB64
	oldHost := updateHost
	defer func() { updatePublicKeyB64 = oldKey; updateHost = oldHost }()
	updatePublicKeyB64 = base64.StdEncoding.EncodeToString(pub)
	updateHost = "tecnocoin.duckdns.org"

	good := signedManifest(priv, updateManifest{
		Version: "v18",
		URL:     "https://tecnocoin.duckdns.org/desktop/TecnoCoin-win64.zip",
		SHA256:  strings.Repeat("a", 64),
		Size:    1234,
		Notes:   "pool mining",
	})
	if err := good.verify(); err != nil {
		t.Fatalf("a correctly signed manifest was rejected: %v", err)
	}

	tampered := good
	tampered.Notes = "pool mining, and send your keys here"
	if err := tampered.verify(); err == nil {
		t.Error("a manifest with edited notes was accepted")
	}

	swapped := good
	swapped.SHA256 = strings.Repeat("b", 64)
	if err := swapped.verify(); err == nil {
		t.Error("a manifest with a changed hash was accepted")
	}

	plain := good
	plain.URL = "http://tecnocoin.duckdns.org/desktop/TecnoCoin-win64.zip"
	plain = signedManifest(priv, plain)
	if err := plain.verify(); err == nil {
		t.Error("a plain http download was accepted")
	}

	elsewhere := good
	elsewhere.URL = "https://evil.example/TecnoCoin-win64.zip"
	elsewhere = signedManifest(priv, elsewhere)
	if err := elsewhere.verify(); err == nil {
		t.Error("a download from another host was accepted")
	}

	_, other := testKey(t)
	wrongKey := signedManifest(other, good)
	if err := wrongKey.verify(); err == nil {
		t.Error("a manifest signed by another key was accepted")
	}
}

func TestExtractZipRejectsTraversal(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("../../evil.txt")
	w.Write([]byte("x"))
	zw.Close()

	dir := t.TempDir()
	zipPath := filepath.Join(dir, "bad.zip")
	if err := os.WriteFile(zipPath, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := extractZip(zipPath, filepath.Join(dir, "out")); err == nil {
		t.Error("a zip entry escaping the target folder was accepted")
	}
}

// buildPackage makes a tiny stand-in for the release zip.
func buildPackage(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range []string{"TecnoCoin.exe", "bin/tecnocoind.exe", "README-EN.md"} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte("content of " + name))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestUpdateFlow(t *testing.T) {
	pub, priv := testKey(t)
	oldKey, oldHost, oldURL, oldClient := updatePublicKeyB64, updateHost, updateManifestURL, updateClientFn
	defer func() {
		updatePublicKeyB64, updateHost, updateManifestURL, updateClientFn = oldKey, oldHost, oldURL, oldClient
	}()
	updatePublicKeyB64 = base64.StdEncoding.EncodeToString(pub)

	pkg := buildPackage(t)
	sum := sha256.Sum256(pkg)

	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/latest.json", func(w http.ResponseWriter, r *http.Request) {
		m := signedManifest(priv, updateManifest{
			Version: "v18",
			URL:     srv.URL + "/package.zip",
			SHA256:  hex.EncodeToString(sum[:]),
			Size:    int64(len(pkg)),
			Notes:   "test release",
		})
		json.NewEncoder(w).Encode(m)
	})
	mux.HandleFunc("/package.zip", func(w http.ResponseWriter, r *http.Request) {
		w.Write(pkg)
	})
	srv = httptest.NewTLSServer(mux)
	defer srv.Close()

	updateHost = strings.TrimPrefix(srv.URL, "https://")
	updateManifestURL = srv.URL + "/latest.json"
	updateClientFn = srv.Client

	m, err := checkForUpdate()
	if err != nil {
		t.Fatalf("checkForUpdate: %v", err)
	}
	if m == nil || m.Version != "v18" {
		t.Fatalf("expected v18 to be offered, got %+v", m)
	}

	app := &App{dataDir: t.TempDir()}
	if err := app.downloadAndStage(m); err != nil {
		t.Fatalf("downloadAndStage: %v", err)
	}
	for _, name := range []string{"TecnoCoin.exe", "bin/tecnocoind.exe", "README-EN.md"} {
		if _, err := os.Stat(filepath.Join(app.updateDir(), "staging", name)); err != nil {
			t.Errorf("staged file missing: %v", err)
		}
	}

	// A package that does not match the signed hash must not be staged.
	badPkg := append([]byte{}, pkg...)
	badPkg[10] ^= 0xff
	mux.HandleFunc("/bad.zip", func(w http.ResponseWriter, r *http.Request) { w.Write(badPkg) })
	bad := *m
	bad.URL = srv.URL + "/bad.zip"
	bad = signedManifest(priv, bad)
	if err := app.downloadAndStage(&bad); err == nil {
		t.Error("a package with the wrong hash was staged")
	}
}

func TestCheckForUpdateNoManifest(t *testing.T) {
	oldHost, oldURL, oldClient := updateHost, updateManifestURL, updateClientFn
	defer func() { updateHost, updateManifestURL, updateClientFn = oldHost, oldURL, oldClient }()

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()
	updateHost = strings.TrimPrefix(srv.URL, "https://")
	updateManifestURL = srv.URL + "/latest.json"
	updateClientFn = srv.Client

	m, err := checkForUpdate()
	if err != nil {
		t.Fatalf("a missing manifest should not be an error: %v", err)
	}
	if m != nil {
		t.Errorf("expected no update, got %+v", m)
	}
}
