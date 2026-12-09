// Command signupdate builds the signed manifest the desktop program's Update
// button reads, and can create the signing key in the first place.
//
//	go run ./cmd/signupdate -genkey
//	go run ./cmd/signupdate -key update.key -version v18 \
//	    -url https://tecnocoin.duckdns.org/desktop/TecnoCoin-win64.zip \
//	    -file TecnoCoin-win64.zip -notes "Pool mining, Update button" > latest.json
//
// The private key must never be committed. The public key it prints goes into
// the program at build time:
//
//	go build -ldflags "-X main.appVersion=v18 -X main.updatePublicKeyB64=<public key>"
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

type manifest struct {
	Version string `json:"version"`
	URL     string `json:"url"`
	SHA256  string `json:"sha256"`
	Size    int64  `json:"size"`
	Notes   string `json:"notes"`
	Sig     string `json:"sig"`
}

func (m manifest) payload() []byte {
	return []byte(strings.Join([]string{
		"tecnocoin-update-v1",
		m.Version,
		m.URL,
		strings.ToLower(m.SHA256),
		strconv.FormatInt(m.Size, 10),
		m.Notes,
	}, "\n"))
}

func main() {
	var (
		genKey  = flag.Bool("genkey", false, "create a new signing key and print it")
		keyPath = flag.String("key", "update.key", "file holding the base64 private key seed")
		version = flag.String("version", "", "version this package is, for example v18")
		url     = flag.String("url", "", "https address the package will be downloaded from")
		file    = flag.String("file", "", "the package zip to hash")
		notes   = flag.String("notes", "", "one line shown to the user")
		out     = flag.String("out", "", "write the manifest here instead of stdout")
	)
	flag.Parse()

	if *genKey {
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			fail(err)
		}
		fmt.Println("public key (put in the build):")
		fmt.Println(base64.StdEncoding.EncodeToString(pub))
		fmt.Println("private key seed (save as", *keyPath, "and never commit it):")
		fmt.Println(base64.StdEncoding.EncodeToString(priv.Seed()))
		return
	}

	if *version == "" || *url == "" || *file == "" {
		fail(fmt.Errorf("-version, -url and -file are required"))
	}
	if !strings.HasPrefix(*url, "https://tecnocoin.duckdns.org/") {
		fail(fmt.Errorf("the download address must start with https://tecnocoin.duckdns.org/"))
	}
	seed, err := os.ReadFile(*keyPath)
	if err != nil {
		fail(err)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(seed)))
	if err != nil || len(raw) != ed25519.SeedSize {
		fail(fmt.Errorf("%s does not hold a base64 Ed25519 seed", *keyPath))
	}
	key := ed25519.NewKeyFromSeed(raw)

	f, err := os.Open(*file)
	if err != nil {
		fail(err)
	}
	defer f.Close()
	h := sha256.New()
	size, err := io.Copy(h, f)
	if err != nil {
		fail(err)
	}

	m := manifest{
		Version: *version,
		URL:     *url,
		SHA256:  hex.EncodeToString(h.Sum(nil)),
		Size:    size,
		Notes:   *notes,
	}
	m.Sig = base64.StdEncoding.EncodeToString(ed25519.Sign(key, m.payload()))

	body, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		fail(err)
	}
	body = append(body, '\n')
	if *out != "" {
		if err := os.WriteFile(*out, body, 0o644); err != nil {
			fail(err)
		}
		return
	}
	os.Stdout.Write(body)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "signupdate:", err)
	os.Exit(1)
}
