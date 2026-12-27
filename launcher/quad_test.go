package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

// fakeGame does what the engine does with its network line (src/netplay.go):
// settings, a few frames, loading together, then a fight of the given length.
func fakeGame(host bool, port int, button uint16, frames int) (got [][]byte, took time.Duration, err error) {
	var c net.Conn
	if host {
		ln, e := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
		if e != nil {
			return nil, 0, e
		}
		defer ln.Close()
		if c, err = ln.Accept(); err != nil {
			return
		}
		c.Write([]byte(magic))
	} else {
		for i := 0; ; i++ {
			if c, err = net.Dial("tcp4", fmt.Sprintf("127.0.0.1:%d", port)); err == nil {
				break
			} else if i > 50 {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(40 * time.Second))
	b := make([]byte, 12)
	io.ReadFull(c, b[:8])
	if !host {
		c.Write([]byte(magic))
	}
	mine := append(binary.LittleEndian.AppendUint32(nil, 5), "hello"...)
	if host {
		c.Write(mine)
	}
	if s, e := quadBytes(c); e != nil || !bytes.Equal(s, mine) {
		return nil, 0, fmt.Errorf("settings %q %v", s, e)
	}
	if !host {
		c.Write(mine)
	}
	for _, n := range []int{20, frames} {
		if host {
			c.Write([]byte{1, 2, 3, 4})
			c.Write([]byte{5, 6, 7, 8})
			c.Write([]byte{0, 0, 0, 0})
			_, err = io.ReadFull(c, b[:4])
		} else {
			_, err = io.ReadFull(c, b[:12])
			c.Write([]byte{0, 0, 0, 0})
		}
		if err != nil {
			return
		}
		in := make(chan []byte, 4096)
		over := make(chan error, 1)
		var inpT atomic.Int32
		go func() {
			for {
				f := make([]byte, 8)
				if _, e := io.ReadFull(c, f[:2]); e != nil {
					over <- e
					return
				}
				if f[1]&0x80 != 0 {
					over <- nil
					return
				}
				io.ReadFull(c, f[2:])
				inpT.Add(1)
				in <- f
			}
		}()
		got = nil
		t0 := time.Now()
		tick := time.NewTicker(time.Second / 60)
		sent := int32(0)
		write := func() {
			if inpT.Load() >= sent {
				f := make([]byte, 8)
				if int(sent)%60 < 3 { // a short tap every second
					binary.LittleEndian.PutUint16(f, button)
				}
				c.Write(f[:2])
				for i := 2; i < 8; i++ {
					c.Write(f[i : i+1])
				}
				sent++
			}
		}
		for len(got) < n {
			write()
			if len(in) > 0 && int(sent) > len(got) {
				got = append(got, <-in)
			}
			select {
			case e := <-over:
				return got, 0, fmt.Errorf("ended early at %d: %v", len(got), e)
			case <-tick.C:
			}
		}
		took = time.Since(t0)
		c.Write([]byte{0xFF, 0xFF})
		if err = <-over; err != nil {
			return
		}
		if n == frames {
			return
		}
		if host {
			c.Write([]byte{quadReady})
			io.ReadFull(c, b[:1])
			c.Write([]byte{quadAck})
		} else {
			io.ReadFull(c, b[:1])
			c.Write([]byte{quadReady})
			io.ReadFull(c, b[:1])
			if b[0] != quadAck {
				return nil, 0, fmt.Errorf("no ack but %x", b[0])
			}
		}
	}
	return
}

func pair(t *testing.T, board, code string) (a, b *peer) {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	t.Cleanup(cancel)
	hb, _ := newBoard(board, code)
	gb, _ := newBoard(board, code)
	notes := hb.listen(ctx, nil)
	c := make(chan *peer, 1)
	go func() {
		p, _ := hostAccept(ctx, hb, nil, notes, func(string) {})
		c <- p
	}()
	b, err := guestConnect(ctx, gb, nil, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	if a = <-c; a == nil {
		t.Fatal("no link")
	}
	t.Cleanup(func() { a.kill(); b.kill() })
	return
}

func TestFourPlayers(t *testing.T) {
	s := fakeBoard()
	defer s.Close()
	defer s.CloseClientConnections()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	const frames, port = 360, 47500
	press := []uint16{0x0011, 0x1A5A, 0x0FF0, 0x1001}
	guests := map[int]*peer{}
	var far []*peer
	for i, code := range []string{"ABCD-2345", "ABCD-2346", "ABCD-2347"} {
		a, b := pair(t, s.URL, code)
		guests[i+2] = a
		far = append(far, b)
	}
	type res struct {
		i    int
		got  [][]byte
		took time.Duration
		err  error
	}
	out := make(chan res, 4)
	run := func(i int) {
		g, d, err := fakeGame(i == 0, port+i, press[i], frames)
		out <- res{i, g, d, err}
	}
	for i, p := range far {
		q, err := joinQuad(ctx, p, port+1+i)
		if err != nil {
			t.Fatal(err)
		}
		defer q.stop()
		go run(i + 1)
	}
	go run(0)
	q := ownQuad(ctx, guests, port)
	defer q.stop()
	var all [4]res
	for range all {
		x := <-out
		if x.err != nil {
			t.Fatal("player", x.i+1, x.err)
		}
		all[x.i] = x
		t.Logf("player %d: %d frames in %v", x.i+1, len(x.got), x.took)
		if x.took > frames*time.Second/60*5/4 {
			t.Error("too slow")
		}
	}
	seen := [4]int{}
	for k := range all[0].got {
		f := all[0].got[k]
		for i := 1; i < 4; i++ {
			if !bytes.Equal(f, all[i].got[k]) {
				t.Fatal("different fights at frame", k)
			}
			if uint16(f[2*i])|uint16(f[2*i+1])<<7 == press[i] {
				seen[i]++
			}
		}
		if binary.LittleEndian.Uint16(f) == press[0] {
			seen[0]++
		}
	}
	for i, n := range seen {
		if n < 15 { // six taps of three frames
			t.Error("player", i+1, "pressed", n)
		}
	}
}
