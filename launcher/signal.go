package main

import (
	"bufio"
	"bytes"
	"compress/flate"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strings"
	"time"
)

// The room code never leaves the two computers. A free public message board
// (ntfy.sh) carries short encrypted notes that say how to reach each other.

const codeAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"

func newCode() string {
	b := make([]byte, 8)
	for i := range b {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(codeAlphabet))))
		if err != nil {
			panic(err)
		}
		b[i] = codeAlphabet[n.Int64()]
	}
	return string(b[:4]) + "-" + string(b[4:])
}

func cleanCode(s string) (string, error) {
	var b strings.Builder
	for _, r := range strings.ToUpper(s) {
		if strings.ContainsRune(codeAlphabet, r) {
			b.WriteRune(r)
		} else if !strings.ContainsRune(" -_\t\r\n\"'", r) {
			return "", fmt.Errorf("the code can't contain %q", string(r))
		}
	}
	c := b.String()
	if len(c) != 8 {
		return "", errors.New("the code should be 8 letters/numbers, like ABCD-2345")
	}
	return c[:4] + "-" + c[4:], nil
}

type note struct {
	From string `json:"f"` // random id of the sender
	To   string `json:"t,omitempty"`
	Kind string `json:"k"` // hello, offer, answer
	SDP  string `json:"s,omitempty"`
}

type board struct {
	base, topic string
	aead        cipher.AEAD
	me          string
}

func newBoard(base, code string) (*board, error) {
	k, err := pbkdf2.Key(sha256.New, code, []byte("ikemen-play-online-v1"), 300000, 64)
	if err != nil {
		return nil, err
	}
	bl, err := aes.NewCipher(k[:32])
	if err != nil {
		return nil, err
	}
	g, err := cipher.NewGCM(bl)
	if err != nil {
		return nil, err
	}
	id := make([]byte, 8)
	rand.Read(id)
	return &board{base: base, topic: "ikgo-" + hex.EncodeToString(k[32:48]), aead: g, me: hex.EncodeToString(id)}, nil
}

func (b *board) seal(n note) (string, error) {
	j, err := json.Marshal(n)
	if err != nil {
		return "", err
	}
	var z bytes.Buffer
	w, _ := flate.NewWriter(&z, 9)
	w.Write(j)
	w.Close()
	nonce := make([]byte, b.aead.NonceSize())
	rand.Read(nonce)
	return base64.RawURLEncoding.EncodeToString(b.aead.Seal(nonce, nonce, z.Bytes(), nil)), nil
}

func (b *board) open(s string) (note, error) {
	var n note
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || len(raw) < b.aead.NonceSize() {
		return n, errors.New("bad note")
	}
	ns := b.aead.NonceSize()
	p, err := b.aead.Open(nil, raw[:ns], raw[ns:], nil)
	if err != nil {
		return n, err
	}
	j, err := io.ReadAll(io.LimitReader(flate.NewReader(bytes.NewReader(p)), 256<<10))
	if err != nil {
		return n, err
	}
	return n, json.Unmarshal(j, &n)
}

func (b *board) post(ctx context.Context, n note) error {
	n.From = b.me
	s, err := b.seal(n)
	if err != nil {
		return err
	}
	if len(s) > 4000 {
		return fmt.Errorf("connection note too long (%d)", len(s))
	}
	var last error
	for i := 0; i < 4; i++ {
		c, cancel := context.WithTimeout(ctx, 15*time.Second)
		req, _ := http.NewRequestWithContext(c, "POST", b.base+"/"+b.topic, strings.NewReader(s))
		res, err := http.DefaultClient.Do(req)
		if err == nil {
			io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
			res.Body.Close()
			cancel()
			if res.StatusCode == 200 {
				return nil
			}
			if res.StatusCode == 429 {
				return errors.New("the free meeting service says too many tries today. Wait a bit and try again")
			}
			err = fmt.Errorf("meeting service answered %s", res.Status)
		} else {
			cancel()
		}
		last = err
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(i+1) * time.Second):
		}
	}
	return fmt.Errorf("can't reach the meeting service (%s). Check your internet. Details: %w", b.base, last)
}

// listen delivers notes from the other side until ctx ends, reconnecting as needed.
func (b *board) listen(ctx context.Context, onUp func()) <-chan note {
	out := make(chan note, 16)
	go func() {
		defer close(out)
		since := fmt.Sprint(time.Now().Add(-15 * time.Second).Unix())
		seen := map[string]bool{}
		up := false
		for ctx.Err() == nil {
			req, _ := http.NewRequestWithContext(ctx, "GET", b.base+"/"+b.topic+"/json?since="+since, nil)
			res, err := http.DefaultClient.Do(req)
			if err == nil && res.StatusCode == 200 {
				if !up && onUp != nil {
					up = true
					onUp()
				}
				sc := bufio.NewScanner(res.Body)
				sc.Buffer(nil, 64<<10)
				for sc.Scan() {
					var ev struct{ ID, Event, Message string }
					if json.Unmarshal(sc.Bytes(), &ev) != nil || ev.Event != "message" || seen[ev.ID] {
						continue
					}
					seen[ev.ID] = true
					since = ev.ID
					n, err := b.open(ev.Message)
					if err != nil || n.From == b.me || (n.To != "" && n.To != b.me) {
						continue
					}
					select {
					case out <- n:
					case <-ctx.Done():
					}
				}
			}
			if err == nil {
				res.Body.Close()
			}
			select {
			case <-ctx.Done():
			case <-time.After(2 * time.Second):
			}
		}
	}()
	return out
}
