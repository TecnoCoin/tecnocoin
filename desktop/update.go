package main

// Updating the program from the TecnoCoin site.
//
// The user presses Update. The program asks the site for a manifest, and only
// installs a package whose SHA-256 and Ed25519 signature both check out
// against the key compiled into this binary. The signed payload covers the
// version, the download address, the package hash, the size and the notes, so
// a changed address or a swapped file fails the check.
//
// Nothing here runs without the button: there is no background update check.

import (
	"archive/zip"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// appVersion is the version this build reports. Release builds override it:
// go build -ldflags "-X main.appVersion=v18".
var appVersion = "v17"

// updatePublicKeyB64 is the Ed25519 public key that signs the update manifest.
// Release builds can replace it: -ldflags "-X main.updatePublicKeyB64=...".
var updatePublicKeyB64 = "ILDQvozDuZXs5d0ueP58sTDQQ1apIXs1wzvnWFhFzpc="

// These are variables so the tests can point them at a local server.
var (
	updateManifestURL = "https://tecnocoin.duckdns.org/desktop/latest.json"
	updateHost        = "tecnocoin.duckdns.org"
	updateClientFn    = updateClient
)

const (
	maxManifestBytes = 64 << 10
	maxPackageBytes  = 200 << 20
)

// UpdateState is what the interface shows about the update button.
type UpdateState struct {
	Current string `json:"current"`
	Status  string `json:"status,omitempty"` // "", checking, latest, downloading, installing, restarting, failed
	Version string `json:"version,omitempty"`
	Error   string `json:"error,omitempty"`
	Busy    bool   `json:"busy"`
}

type updateManifest struct {
	Version string `json:"version"`
	URL     string `json:"url"`
	SHA256  string `json:"sha256"`
	Size    int64  `json:"size"`
	Notes   string `json:"notes"`
	Sig     string `json:"sig"`
}

// payload is the exact byte string the signature covers. Changing any field
// changes the payload, so a tampered manifest stops verifying.
func (m updateManifest) payload() []byte {
	return []byte(strings.Join([]string{
		"tecnocoin-update-v1",
		m.Version,
		m.URL,
		strings.ToLower(m.SHA256),
		strconv.FormatInt(m.Size, 10),
		m.Notes,
	}, "\n"))
}

func updateKey() (ed25519.PublicKey, error) {
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(updatePublicKeyB64))
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil, errors.New("this build has no valid update key")
	}
	return ed25519.PublicKey(b), nil
}

func (m updateManifest) verify() error {
	if strings.TrimSpace(m.Version) == "" || strings.TrimSpace(m.URL) == "" {
		return errors.New("the update information is incomplete")
	}
	if len(strings.TrimSpace(m.SHA256)) != 64 {
		return errors.New("the update information has no valid package hash")
	}
	u, err := url.Parse(m.URL)
	if err != nil || u.Scheme != "https" || !strings.EqualFold(u.Host, updateHost) {
		return fmt.Errorf("an update must come from https://%s", updateHost)
	}
	if m.Size <= 0 || m.Size > maxPackageBytes {
		return errors.New("the update package size is not acceptable")
	}
	key, err := updateKey()
	if err != nil {
		return err
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(m.Sig))
	if err != nil || len(sig) != ed25519.SignatureSize {
		return errors.New("the update is not signed correctly")
	}
	if !ed25519.Verify(key, m.payload(), sig) {
		return errors.New("the update signature does not match: it was not published by the TecnoCoin team")
	}
	return nil
}

// parseVersion turns "v18" or "1.2.3" into numbers so versions compare in
// order rather than alphabetically.
func parseVersion(s string) []int {
	s = strings.TrimSpace(strings.TrimPrefix(strings.ToLower(s), "v"))
	out := []int{}
	for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == '.' || r == '-' || r == '+' }) {
		n := 0
		got := false
		for _, r := range part {
			if r < '0' || r > '9' {
				break
			}
			n = n*10 + int(r-'0')
			got = true
		}
		if !got {
			break
		}
		out = append(out, n)
	}
	return out
}

func versionNewer(a, b string) bool {
	x, y := parseVersion(a), parseVersion(b)
	for i := 0; i < len(x) || i < len(y); i++ {
		var xv, yv int
		if i < len(x) {
			xv = x[i]
		}
		if i < len(y) {
			yv = y[i]
		}
		if xv != yv {
			return xv > yv
		}
	}
	return false
}

// updateClient is the only HTTP client the updater uses. It refuses to follow
// a redirect away from the TecnoCoin host or off https, so a hijacked manifest
// cannot point the download somewhere else.
func updateClient() *http.Client {
	return &http.Client{
		Timeout: 90 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			if req.URL.Scheme != "https" || !strings.EqualFold(req.URL.Host, updateHost) {
				return fmt.Errorf("the update server redirected to %s, which is not allowed", req.URL.Host)
			}
			return nil
		},
	}
}

// checkForUpdate returns nil when there is nothing newer to install.
func checkForUpdate() (*updateManifest, error) {
	req, err := http.NewRequest("GET", updateManifestURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "TecnoCoin/"+appVersion)
	req.Header.Set("Cache-Control", "no-cache")
	resp, err := updateClientFn().Do(req)
	if err != nil {
		return nil, fmt.Errorf("the update server could not be reached: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, nil // no update has been published yet
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the update server answered %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxManifestBytes+1))
	if err != nil {
		return nil, fmt.Errorf("the update information could not be read: %v", err)
	}
	if len(body) > maxManifestBytes {
		return nil, errors.New("the update information is too large")
	}
	var m updateManifest
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, errors.New("the update information is not valid")
	}
	if err := m.verify(); err != nil {
		return nil, err
	}
	if !versionNewer(m.Version, appVersion) {
		return nil, nil
	}
	return &m, nil
}

// ---------- App side ----------

func (a *App) UpdateState() UpdateState {
	a.updMu.Lock()
	defer a.updMu.Unlock()
	st := a.upd
	st.Current = appVersion
	return st
}

func (a *App) setUpdate(st UpdateState) {
	a.updMu.Lock()
	a.upd = st
	a.updMu.Unlock()
}

// UpdateNow is the whole button: check, download, verify, install, restart.
func (a *App) UpdateNow() error {
	a.setUpdate(UpdateState{Status: "checking", Busy: true})
	m, err := checkForUpdate()
	if err != nil {
		a.setUpdate(UpdateState{Status: "failed", Error: err.Error()})
		a.logf("update: %v", err)
		return err
	}
	if m == nil {
		a.setUpdate(UpdateState{Status: "latest"})
		a.logf("update: this is the newest version (%s)", appVersion)
		return nil
	}
	a.logf("update: version %s is available", m.Version)

	a.setUpdate(UpdateState{Status: "downloading", Version: m.Version, Busy: true})
	if err := a.downloadAndStage(m); err != nil {
		a.setUpdate(UpdateState{Status: "failed", Version: m.Version, Error: err.Error()})
		a.logf("update: %v", err)
		return err
	}

	a.setUpdate(UpdateState{Status: "installing", Version: m.Version, Busy: true})
	if err := a.launchUpdater(); err != nil {
		a.setUpdate(UpdateState{Status: "failed", Version: m.Version, Error: err.Error()})
		a.logf("update: %v", err)
		return err
	}
	a.setUpdate(UpdateState{Status: "restarting", Version: m.Version, Busy: true})
	a.logf("update: %s was verified and staged; restarting to install it", m.Version)
	time.Sleep(400 * time.Millisecond)
	if a.backend != nil {
		a.backend.Shutdown()
	}
	os.Exit(0)
	return nil
}

func (a *App) updateDir() string {
	return filepath.Join(a.dataDir, "update")
}

// downloadAndStage fetches the package, checks it against the signed hash and
// unpacks it next to the data folder.
func (a *App) downloadAndStage(m *updateManifest) error {
	dir := a.updateDir()
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("the update folder could not be cleared: %v", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("the update folder could not be created: %v", err)
	}
	zipPath := filepath.Join(dir, "package.zip")

	req, err := http.NewRequest("GET", m.URL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "TecnoCoin/"+appVersion)
	resp, err := updateClientFn().Do(req)
	if err != nil {
		return fmt.Errorf("the update could not be downloaded: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("the update download answered %s", resp.Status)
	}

	f, err := os.OpenFile(zipPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("the update could not be saved: %v", err)
	}
	h := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, maxPackageBytes+1))
	closeErr := f.Close()
	if copyErr != nil {
		return fmt.Errorf("the update download stopped early: %v", copyErr)
	}
	if closeErr != nil {
		return fmt.Errorf("the update could not be saved: %v", closeErr)
	}
	if written > maxPackageBytes {
		return errors.New("the update package is larger than allowed")
	}
	if written != m.Size {
		return fmt.Errorf("the update package is %d bytes but should be %d", written, m.Size)
	}
	got := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(got, m.SHA256) {
		return errors.New("the downloaded file does not match the signed hash, so it was not installed")
	}
	if err := extractZip(zipPath, filepath.Join(dir, "staging")); err != nil {
		return err
	}
	staged := filepath.Join(dir, "staging", "TecnoCoin.exe")
	if st, err := os.Stat(staged); err != nil || st.IsDir() {
		return errors.New("the update package does not contain TecnoCoin.exe")
	}
	_ = os.Remove(zipPath)
	return nil
}

// extractZip unpacks an already verified package, refusing any entry that
// would land outside the target folder.
func extractZip(zipPath, dest string) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("the update package could not be opened: %v", err)
	}
	defer r.Close()
	root := filepath.Clean(dest)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return err
	}
	for _, f := range r.File {
		name := filepath.FromSlash(f.Name)
		clean := filepath.Clean(name)
		if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(os.PathSeparator)) ||
			strings.Contains(clean, ":") {
			return fmt.Errorf("the update package contains an unsafe path (%s)", f.Name)
		}
		target := filepath.Join(root, clean)
		if target != root && !strings.HasPrefix(target, root+string(os.PathSeparator)) {
			return fmt.Errorf("the update package contains an unsafe path (%s)", f.Name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o700); err != nil {
				return err
			}
			continue
		}
		if f.UncompressedSize64 > maxPackageBytes {
			return fmt.Errorf("the update package contains a file that is too large (%s)", f.Name)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o700)
		if err != nil {
			rc.Close()
			return err
		}
		_, copyErr := io.Copy(out, io.LimitReader(rc, maxPackageBytes))
		out.Close()
		rc.Close()
		if copyErr != nil {
			return copyErr
		}
	}
	return nil
}

// launchUpdater starts the verified new program as a small updater: it waits
// for this process to exit, copies the files into place and starts the app
// again. The running program cannot overwrite its own exe on Windows.
func (a *App) launchUpdater() error {
	installDir, err := os.Executable()
	if err != nil {
		return err
	}
	installDir = filepath.Dir(installDir)
	staging := filepath.Join(a.updateDir(), "staging")
	updater := filepath.Join(staging, "TecnoCoin.exe")
	logPath := filepath.Join(a.dataDir, "logs", "update.log")
	cmd := exec.Command(updater, "--apply-update", installDir, "--update-log", logPath)
	cmd.Dir = staging
	hideWindow(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("the updater could not be started: %v", err)
	}
	return nil
}

// ---------- updater side (runs in the new program, after this one exits) ----------

// applyUpdate copies the staged files over the installed program and starts it
// again. It runs from the staging folder, so it can replace the installed exe.
func applyUpdate(installDir, logPath string) {
	logFile, _ := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	logf := func(format string, args ...any) {
		if logFile != nil {
			fmt.Fprintf(logFile, "%s %s\n", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, args...))
		}
	}
	defer func() {
		if logFile != nil {
			logFile.Close()
		}
	}()

	self, err := os.Executable()
	if err != nil {
		logf("updater: cannot find its own path: %v", err)
		return
	}
	staging := filepath.Dir(self)
	logf("updater: copying %s to %s", staging, installDir)

	// Give the old program a moment to close its windows and files.
	time.Sleep(1500 * time.Millisecond)

	var files []string
	err = filepath.Walk(staging, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(staging, path)
		if err != nil {
			return err
		}
		if strings.EqualFold(rel, "TecnoCoin.exe") {
			return nil // copied last
		}
		files = append(files, rel)
		return nil
	})
	if err != nil {
		logf("updater: cannot list the staged files: %v", err)
		updateNotify("The update could not be installed. The details are in:\n" + logPath)
		return
	}
	files = append(files, "TecnoCoin.exe")

	for _, rel := range files {
		src := filepath.Join(staging, rel)
		dst := filepath.Join(installDir, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			logf("updater: cannot create %s: %v", filepath.Dir(dst), err)
			updateNotify("The update could not be installed (the folder cannot be written).\n\nDetails: " + logPath)
			return
		}
		if err := copyFileRetry(src, dst, 90*time.Second); err != nil {
			logf("updater: cannot replace %s: %v", dst, err)
			updateNotify("The update could not be installed.\n\nDetails: " + logPath)
			return
		}
		logf("updater: replaced %s", rel)
	}

	exe := filepath.Join(installDir, "TecnoCoin.exe")
	cmd := exec.Command(exe)
	cmd.Dir = installDir
	if err := cmd.Start(); err != nil {
		logf("updater: the program did not start again: %v", err)
		updateNotify("The update is installed but the program did not start. Open TecnoCoin again from " + installDir)
		return
	}
	logf("updater: started %s (pid %d)", exe, cmd.Process.Pid)
	if runtime.GOOS == "windows" {
		// Let the new program start before the updater's own folder is cleaned.
		time.Sleep(2 * time.Second)
	}
}

// copyFileRetry retries while the file is still locked, which is what a
// running program looks like on Windows.
func copyFileRetry(src, dst string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		err := copyFile(src, dst)
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return err
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".new"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o700)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	// A rename over the old file is atomic where the filesystem allows it and
	// fails cleanly where the old file is still locked.
	if err := os.Rename(tmp, dst); err != nil {
		// Windows cannot rename over an existing file; remove then rename.
		if rmErr := os.Remove(dst); rmErr != nil {
			os.Remove(tmp)
			return err
		}
		if err2 := os.Rename(tmp, dst); err2 != nil {
			os.Remove(tmp)
			return err2
		}
	}
	return nil
}

// cleanUpdateDir removes what is left of a finished update. It runs at start
// up, when nothing is running from the staging folder any more.
func cleanUpdateDir(dataDir string) {
	dir := filepath.Join(dataDir, "update")
	if _, err := os.Stat(dir); err != nil {
		return
	}
	_ = os.RemoveAll(dir)
}
