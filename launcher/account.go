package main

// Accounts without a server: username + password always give the same Ed25519
// key, so one login works on any PC and nothing is sent anywhere.

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/argon2"
)

type account struct {
	Name string
	key  ed25519.PrivateKey
}

type savedAccount struct {
	Name, Seed string
}

var commonPasswords = strings.Fields("password password1 password123 12345678 123456789 1234567890 qwertyui qwerty123 qwertyuiop iloveyou 11111111 00000000 abc12345 abcd1234 letmein1 sunshine princess football baseball trustno1 superman whiplash whiplash1 passw0rd welcome1 1q2w3e4r")

func checkPassword(user, pass string) string {
	low := strings.ToLower(pass)
	if len([]rune(pass)) < 8 {
		return "The password needs at least 8 characters."
	}
	if low == strings.ToLower(user) {
		return "The password can't be your username."
	}
	for _, c := range commonPasswords {
		if low == c {
			return "That password is too common."
		}
	}
	return ""
}

// signIn derives the identity. There is nothing to "look up": a mistyped
// password simply gives a different #TAG.
func signIn(user, pass string) (*account, error) {
	if s := checkName(user); s != "" {
		return nil, errors.New(s)
	}
	if s := checkPassword(user, pass); s != "" {
		return nil, errors.New(s)
	}
	seed := argon2.IDKey([]byte(pass), []byte("whiplash-account-v1|"+strings.ToLower(user)), 3, 64<<10, 4, ed25519.SeedSize)
	return &account{Name: user, key: ed25519.NewKeyFromSeed(seed)}, nil
}

func (c *account) pub() string { return hex.EncodeToString(c.key.Public().(ed25519.PublicKey)) }

func tagOf(pub []byte) string {
	h := sha256.Sum256(pub)
	return base32.StdEncoding.EncodeToString(h[:])[:5]
}

func (c *account) display() string { return c.Name + "#" + tagOf(c.key.Public().(ed25519.PublicKey)) }

// shown is our name as other players see it.
func (a *app) shown(c *account) string {
	return a.dispName(c) + "#" + tagOf(c.key.Public().(ed25519.PublicKey))
}

// xkey is the key friends use to make a private topic with us.
func (c *account) xkey() *ecdh.PrivateKey {
	h := sha256.Sum256(append([]byte("whiplash-x25519|"), c.key.Seed()...))
	k, _ := ecdh.X25519().NewPrivateKey(h[:])
	return k
}

func (a *app) account() *account {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.acct
}

// useAccount makes c the signed-in account (nil signs out) and saves it.
func (a *app) useAccount(c *account) error {
	f := filepath.Join(a.home, "account.json")
	a.mu.Lock()
	defer a.mu.Unlock()
	a.acct = c
	if c == nil {
		a.me.Name, a.me.Disp = "Player", ""
		err := os.Remove(f)
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	a.me.Name = a.shown(c)
	sealed, err := protect(c.key.Seed())
	if err != nil {
		return err
	}
	b, _ := json.Marshal(savedAccount{c.Name, hex.EncodeToString(sealed)})
	os.Remove(f)
	if err := os.WriteFile(f, b, 0o600); err != nil {
		return err
	}
	// what goes into launcher/owner.txt to make this account the owner
	return os.WriteFile(filepath.Join(a.home, "my_public_key.txt"), []byte(c.pub()+"\n"), 0o644)
}

func (a *app) loadAccount() {
	b, err := os.ReadFile(filepath.Join(a.home, "account.json"))
	var s savedAccount
	if err != nil || json.Unmarshal(b, &s) != nil || checkName(s.Name) != "" {
		return
	}
	raw, err := hex.DecodeString(s.Seed)
	if err != nil {
		return
	}
	seed, err := unprotect(raw)
	if err != nil || len(seed) != ed25519.SeedSize {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.acct = &account{Name: s.Name, key: ed25519.NewKeyFromSeed(seed)}
	a.me.Name = a.shown(a.acct)
}

// proof is what a signature in the handshake covers: who is talking over which
// encrypted connection, and both fresh random numbers.
func proof(signerFp, checkerFp, checkerNonce, signerNonce string, x string) []byte {
	return []byte(strings.Join([]string{"whiplash-auth-v1", signerFp, checkerFp, checkerNonce, signerNonce, x}, "\n"))
}

func checkProof(pub, sig string, data []byte) ([]byte, error) {
	k, err1 := hex.DecodeString(pub)
	s, err2 := hex.DecodeString(sig)
	if err1 != nil || err2 != nil || len(k) != ed25519.PublicKeySize || !ed25519.Verify(k, data, s) {
		return nil, errors.New("Couldn't check who the other player is.")
	}
	return k, nil
}

func nonce() string {
	b := make([]byte, 24)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// dtlsPrint pulls the certificate fingerprint out of a session description.
func dtlsPrint(sdp string) string {
	for _, l := range strings.Split(sdp, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(l), "a=fingerprint:"); ok {
			return strings.ToLower(v)
		}
	}
	return ""
}

// authenticate proves both sides own the keys in their hellos. It returns the
// other player's name as it should be shown.
func (r *room) authenticate(p *peer, me *account, mine, theirs msg) (string, error) {
	l, rem := p.pc.LocalDescription(), p.pc.RemoteDescription()
	if l == nil || rem == nil {
		return "", errors.New("Couldn't check who the other player is.")
	}
	lf, rf := dtlsPrint(l.SDP), dtlsPrint(rem.SDP)
	sig := ed25519.Sign(me.key, proof(lf, rf, theirs.Nonce, mine.Nonce, mine.X))
	if err := sendMsg(p, msg{T: "auth", Sig: hex.EncodeToString(sig)}); err != nil {
		return "", err
	}
	f, err := expect(p.ctl, 'K')
	if err != nil {
		return "", err
	}
	var m msg
	if err := json.Unmarshal(f.data, &m); err != nil {
		return "", err
	}
	k, err := checkProof(theirs.Pub, m.Sig, proof(rf, lf, mine.Nonce, theirs.Nonce, theirs.X))
	if err != nil {
		return "", err
	}
	if theirs.Pub == me.pub() {
		return "", errors.New("Both players are signed in to the same account.")
	}
	name := showName(theirs.Name, tagOf(k))
	user := theirs.User
	if checkName(user) != "" {
		user = ""
	}
	r.a.met(me, theirs.Pub, theirs.X, name, user)
	return name, nil
}
