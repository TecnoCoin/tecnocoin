package main

import (
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

// Atomic unit: 1 TEC = 10^11 atomic (11 decimals).
const atomicPerTEC = "100000000000"

type Backend interface {
	State() (State, error)
	CreateWallet(name, password string) (seed string, err error)
	RestoreWallet(name, password, seed string) error
	OpenWallet(name, password string) error
	WalletHasNoPassword() bool
	CloseWallet() error
	ChangeWalletPassword(oldPassword, newPassword string) error
	RescanBlockchain() error
	ReconnectDaemon() error
	StartNode() error
	Send(address, amountTEC string) (txid, feeTEC string, err error)
	StartMining(threads int) error
	StopMining() error
	StartPoolMining(threads int) error
	StopPoolMining() error
	WalletFile() string
	Shutdown()
}

type State struct {
	Node      NodeState   `json:"node"`
	Wallet    WalletState `json:"wallet"`
	Pool      PoolState   `json:"pool"`
	Update    UpdateState `json:"update"`
	Peer      string      `json:"peer"`
	Demo      bool        `json:"demo"`
	Ready     bool        `json:"ready"`
	Error     string      `json:"error,omitempty"`
	ErrorCode string      `json:"error_code,omitempty"`
	Log       []string    `json:"log"`
	Data      string      `json:"data_dir"`
}

type NodeState struct {
	Running  bool   `json:"running"`
	Height   int64  `json:"height"`
	Target   int64  `json:"target_height"`
	Peers    int    `json:"peers"`
	Syncing  bool   `json:"syncing"`
	Mining   bool   `json:"mining"`
	Hashrate string `json:"hashrate"`
	Threads  int    `json:"threads"`
	Status   string `json:"status"`
	Busy     bool   `json:"busy_syncing"`
	Reused   bool   `json:"reused"`
	TopHash  string `json:"top_block_hash"`
	Nettype  string `json:"nettype"`
}

type WalletState struct {
	Open          bool     `json:"open"`
	Name          string   `json:"name"`
	Address       string   `json:"address"`
	Balance       string   `json:"balance"`
	Unlocked      string   `json:"unlocked"`
	Locked        string   `json:"locked"`
	Wallets       []string `json:"wallets"`
	Height        int64    `json:"height"`
	RestoreHeight int64    `json:"restore_height"`
	FounderMatch  string   `json:"founder_match"` // match, other, or empty when unknown
	Unprotected   bool     `json:"unprotected"`   // the keys file stores its secret keys unencrypted
}

// uiError carries a stable code that the interface translates, plus an English fallback.
type uiError struct {
	code string
	msg  string
}

func (e *uiError) Error() string { return e.msg }

func uiErr(code, msg string) error { return &uiError{code: code, msg: msg} }

// errorCode returns the code of a uiError, or "" when the error has none.
func errorCode(err error) string {
	var ue *uiError
	if errors.As(err, &ue) {
		return ue.code
	}
	return ""
}

var decimalRe = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)

// checkSeed accepts the 25 recovery words and returns them in one normalized form.
func checkSeed(seed string) (string, error) {
	words := strings.Fields(seed)
	if len(words) != 25 {
		return "", uiErr("seedwords", fmt.Sprintf("the recovery phrase must be 25 words, this one has %d", len(words)))
	}
	for _, w := range words {
		if len(w) < 3 || len(w) > 24 {
			return "", uiErr("seedword", fmt.Sprintf("the word %q does not look like a recovery word", w))
		}
	}
	return strings.ToLower(strings.Join(words, " ")), nil
}

// tecToAtomic converts a decimal TEC string ("12.5") to the atomic integer as a decimal string,
// without floating point, so no precision is ever lost.
func tecToAtomic(tec string) (string, error) {
	tec = strings.TrimSpace(tec)
	if tec == "" {
		return "", uiErr("amount", "empty amount")
	}
	if !decimalRe.MatchString(tec) {
		return "", uiErr("amount", "the amount must be a number like 1.5")
	}
	parts := strings.SplitN(tec, ".", 2)
	whole := parts[0]
	frac := ""
	if len(parts) == 2 {
		frac = parts[1]
	}
	if len(frac) > 11 {
		return "", uiErr("amount", "too many decimals (11 at most)")
	}
	for len(frac) < 11 {
		frac += "0"
	}
	v, ok := new(big.Int).SetString(whole+frac, 10)
	if !ok {
		return "", uiErr("amount", "bad amount")
	}
	if v.Sign() <= 0 {
		return "", uiErr("amountzero", "the amount must be greater than zero")
	}
	return v.String(), nil
}

// atomicToTEC formats an atomic decimal string as TEC with up to 11 decimals, trimming zeros.
func atomicToTEC(atomic string) string {
	atomic = strings.TrimSpace(atomic)
	if atomic == "" {
		return "0"
	}
	v, ok := new(big.Int).SetString(atomic, 10)
	if !ok {
		return "0"
	}
	neg := v.Sign() < 0
	if neg {
		v.Abs(v)
	}
	unit, _ := new(big.Int).SetString(atomicPerTEC, 10)
	whole := new(big.Int).Quo(v, unit)
	frac := new(big.Int).Rem(v, unit)
	fracStr := strings.TrimRight(fmt.Sprintf("%011d", frac), "0")
	out := whole.String()
	if fracStr != "" {
		out += "." + fracStr
	}
	if neg {
		out = "-" + out
	}
	return out
}

// atomicDiff returns a-b as a decimal string, never below zero.
func atomicDiff(a, b string) string {
	x, ok1 := new(big.Int).SetString(strings.TrimSpace(a), 10)
	y, ok2 := new(big.Int).SetString(strings.TrimSpace(b), 10)
	if !ok1 || !ok2 {
		return "0"
	}
	d := new(big.Int).Sub(x, y)
	if d.Sign() < 0 {
		return "0"
	}
	return d.String()
}

// validAddress does a cheap sanity check before sending; the wallet itself validates fully.
func validAddress(a string) bool {
	a = strings.TrimSpace(a)
	return len(a) == 97 && strings.HasPrefix(a, "T")
}

func normalizeWalletName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", uiErr("name", "enter a wallet name")
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
		default:
			return "", uiErr("name", "the wallet name may only contain letters, digits, - and _")
		}
	}
	if len(name) > 40 {
		return "", uiErr("name", "the wallet name is too long")
	}
	return name, nil
}

func checkPassword(pw string) error {
	if len(pw) < 8 {
		return uiErr("short", "the password must be at least 8 characters")
	}
	return nil
}

func intToString(v int64) string { return strconv.FormatInt(v, 10) }

func parseInt(s string) int64 {
	v, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return v
}
