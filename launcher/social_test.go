package main

import (
	"crypto/ed25519"
	"encoding/hex"
	"os"
	"strings"
	"testing"
)

func TestNames(t *testing.T) {
	for _, n := range []string{"Cassandra", "Essex", "Dickens", "Hancock", "raccoon", "nightfall", "Scunthorpe", "Sussex_1", "peacock", "grape", "Knight99", "Assassin", "Grass", "Classic", "Title", "Analyst", "Cucumber", "Nigeria", "Shoe", "xX_Dragon_Xx"} {
		if checkName(n) != "" {
			t.Error("refused", n)
		}
	}
	// rot13, to keep the source clean
	for _, n := range []string{"shpx", "SHPXlbh", "s_h-p_x", "shhhhpxx", "fu1g", "5uvg", "n55", "Ovt_Nff", "K_avtt3e_K", "a1tt4", "snttbg99", "o1gpu", "phag", "onqshpxre", "u1gy3e"} {
		if !rudeName(rot13(strings.ToLower(n))) {
			t.Error("allowed rot13", n)
		}
	}
	for _, n := range []string{"ab", "abcdefghijklmno", "has space", "a#b"} {
		if checkName(n) == "" {
			t.Error("bad shape", n)
		}
	}
	if showName("x y", "ABCDE") != "Player#ABCDE" || showName("Essex", "ABCDE") != "Essex#ABCDE" {
		t.Error("showName")
	}
}

func TestAccount(t *testing.T) {
	a1, err := signIn("Tester", "correct horse")
	if err != nil {
		t.Fatal(err)
	}
	a2, _ := signIn("tester", "correct horse")
	a3, _ := signIn("tester", "wrong horse!")
	if a1.pub() != a2.pub() || a1.pub() == a3.pub() {
		t.Fatal("derivation")
	}
	for _, p := range []string{"short", "password", "Tester12"} {
		if _, err := signIn("tester12", p); err == nil {
			t.Error("weak password", p)
		}
	}
	a := &app{home: t.TempDir()}
	if err := a.useAccount(a1); err != nil {
		t.Fatal(err)
	}
	b := &app{home: a.home}
	b.loadAccount()
	if b.acct == nil || b.acct.pub() != a1.pub() || b.me.Name != a1.display() {
		t.Fatal("reload")
	}
	d, _ := os.ReadFile(a.home + "/account.json")
	if strings.Contains(string(d), "horse") {
		t.Fatal("password saved")
	}
	good := ed25519.Sign(a1.key, proof("a", "b", "n1", "n2", "x"))
	if _, err := checkProof(a1.pub(), hexs(good), proof("a", "b", "n1", "n2", "x")); err != nil {
		t.Fatal(err)
	}
	if _, err := checkProof(a1.pub(), hexs(good), proof("a", "c", "n1", "n2", "x")); err == nil {
		t.Fatal("other connection accepted")
	}
}

func TestFriends(t *testing.T) {
	one, _ := signIn("alpha", "correct horse")
	two, _ := signIn("bravo", "correct horse")
	x := func(c *account) string { return hexs(c.xkey().PublicKey().Bytes()) }
	p, _ := pairBoard("u", one, x(two))
	q, _ := pairBoard("u", two, x(one))
	s, _ := p.seal(note{From: p.me, Kind: "fadd"})
	n, err := q.open(s)
	if err != nil || p.topic != q.topic || p.me == q.me {
		t.Fatal("pair", err)
	}
	f := &friend{Out: true}
	f.hear(n, 100)
	if !f.mutual() {
		t.Fatal("not friends")
	}
	f.hear(note{Kind: "inv", SDP: "ABCD-2345"}, 200)
	if l := friendLines(map[string]*friend{"k": f}, 201); !strings.Contains(l[0], "|invite|") {
		t.Fatal(l)
	}
	f.Blocked = true
	f.hear(note{Kind: "fadd"}, 300)
	if f.mutual() {
		t.Fatal("blocked")
	}
}

func TestTamper(t *testing.T) {
	owner, _ := signIn("owner", "correct horse")
	other, _ := signIn("other", "correct horse")
	defer func(k string) { ownerKey = k }(ownerKey)
	a := &app{base: t.TempDir(), home: t.TempDir(), official: manifest{}}
	ownerKey = ""
	if !a.filesGood() {
		t.Fatal("no owner, no check")
	}
	ownerKey = owner.pub()
	if a.filesGood() {
		t.Fatal("unsigned accepted")
	}
	a.useAccount(other)
	if a.isOwner() || a.publish() == nil {
		t.Fatal("stranger published")
	}
	a.useAccount(owner)
	if err := a.publish(); err != nil || !a.filesGood() {
		t.Fatal("publish", err)
	}
	a.scripts = "changed"
	if a.filesGood() {
		t.Fatal("change accepted")
	}
}

func TestOnlineNeedsAccount(t *testing.T) {
	a := &app{home: t.TempDir(), dir: t.TempDir()}
	os.MkdirAll(a.dir+"/save/online", 0o755)
	if !a.social("ranked") || a.st["mode"] != "over" || a.social("leave") {
		t.Fatal("gate")
	}
}

func hexs(b []byte) string { return hex.EncodeToString(b) }
