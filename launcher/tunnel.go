package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	mrand "math/rand/v2"
	"net"
	"sync"
	"time"
)

// Ports used by Ikemen GO 1.0.0 (src/netplay.go, src/rollback.go):
// host listens on TCP 7500 and UDP 7600 and talks to <guest>:7550,
// guest uses UDP 7550 and talks to <host>:7500/tcp and <host>:7600/udp.
// Each side of the tunnel plays the part of the missing computer on 127.0.0.1.
const (
	portTCP      = 7500
	portGuestUDP = 7550
	portHostUDP  = 7600
)

type tunnel struct {
	p     *peer
	host  bool
	mu    sync.Mutex
	conns map[uint32]*tconn
	next  uint32
	uc    *net.UDPConn
	ln    net.Listener
}

type tconn struct {
	c  net.Conn
	q  chan []byte
	ok chan bool
	no chan struct{}
	x  sync.Once
}

func (t *tconn) close() { t.x.Do(func() { close(t.no) }) }

func startTunnel(p *peer, host bool) (*tunnel, error) {
	t := &tunnel{p: p, host: host, conns: map[uint32]*tconn{}, next: mrand.Uint32()}
	lo := net.IPv4(127, 0, 0, 1)
	mine, theirs := portGuestUDP, portHostUDP
	if !host {
		mine, theirs = portHostUDP, portGuestUDP
	}
	uc, err := net.ListenUDP("udp4", &net.UDPAddr{IP: lo, Port: mine})
	if err != nil {
		return nil, fmt.Errorf("port %d is busy. Close other copies of Ikemen GO or Play Online and try again (%w)", mine, err)
	}
	uc.SetReadBuffer(1 << 20)
	t.uc = uc
	if !host {
		t.ln, err = net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", portTCP))
		if err != nil {
			uc.Close()
			return nil, fmt.Errorf("port %d is busy. Close other copies of Ikemen GO or Play Online and try again (%w)", portTCP, err)
		}
		go t.accept()
	}
	dst := &net.UDPAddr{IP: lo, Port: theirs}
	f := func(b []byte) { uc.WriteToUDP(b, dst) }
	p.onUDP.Store(&f)
	go func() {
		buf := make([]byte, 65536)
		for {
			n, a, err := uc.ReadFromUDP(buf[1:])
			if errors.Is(err, net.ErrClosed) {
				return
			}
			// Windows reports "connection reset" here while the game isn't listening yet.
			if err != nil {
				select {
				case <-p.dead:
					return
				case <-time.After(2 * time.Millisecond):
				}
				continue
			}
			if a.Port != theirs {
				continue
			}
			buf[0] = 0
			p.udp.Send(buf[:n+1])
		}
	}()
	h := t.handle
	p.sink.Store(&h)
	return t, nil
}

func (t *tunnel) stop() {
	t.p.onUDP.Store(nil)
	t.p.sink.Store(nil)
	t.mu.Lock()
	ids := []uint32{}
	for id := range t.conns {
		ids = append(ids, id)
	}
	t.mu.Unlock()
	for _, id := range ids {
		t.drop(id)
	}
	t.uc.Close()
	if t.ln != nil {
		t.ln.Close()
	}
}

func (t *tunnel) add(id uint32, c net.Conn) *tconn {
	if tc, ok := c.(*net.TCPConn); ok {
		tc.SetNoDelay(true)
	}
	tc := &tconn{c: c, q: make(chan []byte, 1024), ok: make(chan bool, 1), no: make(chan struct{})}
	t.mu.Lock()
	t.conns[id] = tc
	t.mu.Unlock()
	go func() { // writer: one Write per message, the engine reads small fields in one go
		defer c.Close()
		for {
			select {
			case b := <-tc.q:
				if _, err := c.Write(b); err != nil {
					return
				}
			case <-tc.no:
				for { // deliver what already arrived before hanging up
					select {
					case b := <-tc.q:
						if _, err := c.Write(b); err != nil {
							return
						}
					default:
						return
					}
				}
			}
		}
	}()
	return tc
}

func (t *tunnel) drop(id uint32) {
	t.mu.Lock()
	tc := t.conns[id]
	delete(t.conns, id)
	t.mu.Unlock()
	if tc != nil {
		tc.close()
	}
}

func (t *tunnel) readLoop(id uint32, c net.Conn) {
	buf := make([]byte, 65536)
	for {
		n, err := c.Read(buf[4:])
		if n > 0 {
			binary.BigEndian.PutUint32(buf, id)
			if t.p.game.send('D', buf[:n+4]) != nil {
				break
			}
		}
		if err != nil {
			break
		}
	}
	t.p.game.send('C', u32(id))
	t.drop(id)
}

func (t *tunnel) accept() {
	for {
		c, err := t.ln.Accept()
		if err != nil {
			return
		}
		t.next++
		id := t.next
		tc := t.add(id, c)
		go func() {
			if t.p.game.send('O', u32(id)) != nil {
				t.drop(id)
				return
			}
			select {
			case ok := <-tc.ok:
				if ok {
					t.readLoop(id, c)
					return
				}
			case <-time.After(5 * time.Second):
				t.p.game.send('C', u32(id))
			}
			t.drop(id)
		}()
	}
}

// handle takes one game frame from the other computer.
func (t *tunnel) handle(f frame) {
	if len(f.data) < 4 {
		return
	}
	id := binary.BigEndian.Uint32(f.data)
	t.mu.Lock()
	tc := t.conns[id]
	t.mu.Unlock()
	switch f.kind {
	case 'O':
		if !t.host || tc != nil {
			return
		}
		c, err := net.DialTimeout("tcp4", fmt.Sprintf("127.0.0.1:%d", portTCP), 500*time.Millisecond)
		if err != nil {
			t.p.game.send('C', f.data[:4])
			return
		}
		t.add(id, c)
		t.p.game.send('A', f.data[:4])
		go t.readLoop(id, c)
	case 'A':
		if tc != nil {
			select {
			case tc.ok <- true:
			default:
			}
		}
	case 'D':
		if tc != nil {
			select {
			case tc.q <- f.data[4:]:
			default: // the game stopped reading; give up on this link rather than stall
				t.drop(id)
			}
		}
	case 'C':
		if tc != nil {
			select {
			case tc.ok <- false:
			default:
			}
			t.drop(id)
		}
	}
}
