package main

// Changed game files can't go online, unless the owner signed them.

import (
	"crypto/ed25519"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

//go:embed owner.txt
var ownerFile string

// ownerKey is the owner's public key in hex; empty turns the check off.
var ownerKey = strings.TrimSpace(ownerFile)

const tamperText = "Your game files were changed or are out of date. Please reinstall the game."

// signedData covers the version, the game folders and the engine's scripts.
// Characters and stages the player added are not part of either.
func (a *app) signedData() []byte {
	keys := make([]string, 0, len(a.official))
	for k := range a.official {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	fmt.Fprintln(h, a.scripts)
	for _, k := range keys {
		fmt.Fprintf(h, "%q %s\n", k, a.official[k].H)
	}
	return []byte("whiplash-files-v1\n" + version + "\n" + hex.EncodeToString(h.Sum(nil)))
}

func (a *app) sigFile() string { return filepath.Join(a.base, "whiplash.sig") }

func (a *app) filesGood() bool {
	if ownerKey == "" {
		return true
	}
	k, err1 := hex.DecodeString(ownerKey)
	b, err2 := os.ReadFile(a.sigFile())
	if err1 != nil || err2 != nil || len(k) != ed25519.PublicKeySize {
		return false
	}
	s, err := hex.DecodeString(strings.TrimSpace(string(b)))
	return err == nil && ed25519.Verify(k, a.signedData(), s)
}

func (a *app) isOwner() bool {
	c := a.account()
	return c != nil && ownerKey != "" && strings.EqualFold(c.pub(), ownerKey)
}

func (a *app) publish() error {
	if !a.isOwner() {
		return errors.New("Only the owner can publish.")
	}
	s := ed25519.Sign(a.account().key, a.signedData())
	return os.WriteFile(a.sigFile(), []byte(hex.EncodeToString(s)+"\n"), 0o644)
}
