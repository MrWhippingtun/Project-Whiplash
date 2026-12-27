package main

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

// The engine links two computers. A 2v2 has up to four people, so here every
// game believes it plays online against one other computer: its own launcher.
//
//	player 1's game is the engine's "host". Its launcher gathers what everybody
//	presses and sends one stream of frames to all games, its own included.
//	each frame is one engine input: the buttons are player 1's, and the six
//	analog bytes carry the buttons of players 2, 3 and 4 (balance.zss unpacks
//	them). All games run the same frames, so they show the same fight.
//
// The game uses its older, simple network code for this (src/netplay.go).

const (
	magic      = "IKEMENGO"
	quadReady  = 0xC7
	quadAck    = 0x7C
	quadGone   = 1 << 13 // the menu button, unused in a fight: this player left
	quadBlank  = 2       // frames sent ahead, so the games never wait on us
	quadRepeat = 8       // frames in one fast packet; lost ones are covered by the next
)

type quadFrame [8]byte

// quadPack puts four players' buttons into one engine input. Every byte stays
// below 128: the engine takes a negative number for the end.
func quadPack(b [4]uint16) (f quadFrame) {
	binary.LittleEndian.PutUint16(f[:], b[0]&0x1FFF)
	for i := 1; i < 4; i++ {
		f[2*i] = byte(b[i] & 127)
		f[2*i+1] = byte(b[i] >> 7 & 127)
	}
	return f
}

// inbox puts numbered things back in order and drops doubles.
type inbox struct {
	mu   sync.Mutex
	got  map[uint64][]byte
	next map[byte]uint32
	bell chan struct{}
}

func newInbox() *inbox {
	return &inbox{got: map[uint64][]byte{}, next: map[byte]uint32{}, bell: make(chan struct{}, 1)}
}

func (q *inbox) put(epoch byte, seq uint32, b []byte) {
	q.mu.Lock()
	if seq >= q.next[epoch] && seq < q.next[epoch]+4096 {
		q.got[uint64(epoch)<<32|uint64(seq)] = b
	}
	q.mu.Unlock()
	select {
	case q.bell <- struct{}{}:
	default:
	}
}

func (q *inbox) pop(epoch byte) ([]byte, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	k := uint64(epoch)<<32 | uint64(q.next[epoch])
	b, ok := q.got[k]
	if ok {
		delete(q.got, k)
		q.next[epoch]++
	}
	return b, ok
}

// packet reads "epoch, number of the last, then things of the given size".
func (q *inbox) packet(b []byte, size int) {
	if len(b) < 5+size || (len(b)-5)%size != 0 {
		return
	}
	n := uint32((len(b) - 5) / size)
	last := binary.BigEndian.Uint32(b[1:])
	for i := uint32(0); i < n && i <= last; i++ {
		end := len(b) - int(i)*size
		q.put(b[0], last-i, append([]byte(nil), b[end-size:end]...))
	}
}

// outbox sends each thing once for certain, and again and again the fast way.
type outbox struct {
	epoch byte
	seq   uint32
	past  []byte
	size  int
}

func (o *outbox) add(b []byte, ps []*peer, kind byte) {
	o.past = append(o.past, b...)
	if len(o.past) > quadRepeat*o.size {
		o.past = append([]byte(nil), o.past[len(o.past)-quadRepeat*o.size:]...)
	}
	head := binary.BigEndian.AppendUint32([]byte{0, o.epoch}, o.seq)
	fast := append(append([]byte(nil), head...), o.past...)
	sure := append(append([]byte(nil), head[1:]...), b...)
	for _, p := range ps {
		p.send(fast)
		p.game.send(kind, sure)
	}
	o.seq++
}

type quad struct {
	cancel context.CancelFunc
	done   chan struct{}
	err    error
}

func (q *quad) stop() {
	q.cancel()
	<-q.done
}

type quadGuest struct {
	p     *peer
	seat  int
	in    *inbox
	word  chan byte // what it says besides buttons: u, l
	queue []uint16
	last  uint16
	seen  uint32 // how many frames its game has played
	moved time.Time
	gone  bool
}

func (g *quadGuest) wait(ctx context.Context, w byte, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	for !g.gone {
		select {
		case x := <-g.word:
			if x == w {
				return
			}
		case <-g.p.dead:
			g.gone = true
		case <-t.C:
			g.gone = true
		case <-ctx.Done():
			return
		}
	}
}

// pull takes what arrived; press gives this frame's buttons.
func (g *quadGuest) pull(epoch byte) {
	select {
	case <-g.p.dead:
		g.gone = true
	default:
	}
	for {
		b, ok := g.in.pop(epoch)
		if !ok {
			return
		}
		g.queue = append(g.queue, binary.LittleEndian.Uint16(b)&0x1FFF)
		g.seen++
		g.moved = time.Now()
	}
}

func (g *quadGuest) press() uint16 {
	if g.gone {
		return quadGone
	}
	for len(g.queue) > 5 { // too far behind: join two frames, so no press is lost
		g.queue[1] |= g.queue[0]
		g.queue = g.queue[1:]
	}
	if len(g.queue) > 0 {
		g.last, g.queue = g.queue[0], g.queue[1:]
	}
	return g.last
}

// ownQuad runs a fight on player 1's computer. seats are 2 to 4.
func ownQuad(ctx context.Context, guests map[int]*peer, port int) *quad {
	ctx, cancel := context.WithCancel(ctx)
	q := &quad{cancel: cancel, done: make(chan struct{})}
	var gs []*quadGuest
	var ps []*peer
	for seat := 2; seat <= 4; seat++ {
		p := guests[seat]
		if p == nil {
			continue
		}
		g := &quadGuest{p: p, seat: seat, in: newInbox(), word: make(chan byte, 16)}
		gs, ps = append(gs, g), append(ps, p)
		sink := func(f frame) {
			if f.kind == 'i' {
				g.in.packet(f.data, 2)
				return
			}
			select {
			case g.word <- f.kind:
			default:
			}
		}
		fast := func(b []byte) { g.in.packet(b, 2) }
		p.sink.Store(&sink)
		p.onUDP.Store(&fast)
	}
	go func() {
		defer close(q.done)
		defer cancel()
		defer func() {
			for _, p := range ps {
				p.sink.Store(nil)
				p.onUDP.Store(nil)
			}
		}()
		q.err = quadOwner(ctx, gs, ps, port)
	}()
	return q
}

func quadOwner(ctx context.Context, gs []*quadGuest, ps []*peer, port int) error {
	var c net.Conn
	for {
		var err error
		c, err = net.DialTimeout("tcp4", fmt.Sprintf("127.0.0.1:%d", port), 500*time.Millisecond)
		if err == nil {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	defer c.Close()
	defer context.AfterFunc(ctx, func() { c.Close() })()
	all := func(kind byte, b []byte) {
		for _, p := range ps {
			p.game.send(kind, b)
		}
	}
	defer all('X', nil)
	hi := make([]byte, 8)
	if _, err := io.ReadFull(c, hi); err != nil || string(hi) != magic {
		return errors.New("the game didn't answer")
	}
	c.Write(hi)
	settings, err := quadBytes(c)
	if err != nil {
		return err
	}
	all('J', settings)
	c.Write(settings) // everybody has the same version, so we agree with all of it
	var first []byte
	for epoch := byte(1); ; {
		// random seed, clock, clock again
		start := make([]byte, 12)
		copy(start, first)
		if _, err := io.ReadFull(c, start[len(first):]); err != nil {
			return err
		}
		first = nil
		all('S', append([]byte{epoch}, start...))
		c.Write(start[8:])
		for _, g := range gs {
			g.wait(ctx, 'u', 30*time.Second)
			g.queue, g.last, g.seen, g.moved = nil, 0, 0, time.Now()
		}
		out := outbox{epoch: epoch, size: 8}
		emit := func(mine uint16) error {
			b := [4]uint16{mine}
			for _, g := range gs {
				b[g.seat-1] = g.press()
			}
			f := quadPack(b)
			out.add(f[:], ps, 'F')
			_, err := c.Write(f[:])
			return err
		}
		for i := 0; i < quadBlank; i++ {
			if err := emit(0); err != nil {
				return err
			}
		}
		for {
			var in [8]byte
			if _, err := io.ReadFull(c, in[:2]); err != nil {
				return err
			}
			if in[1]&0x80 != 0 {
				break
			}
			if _, err := io.ReadFull(c, in[2:]); err != nil {
				return err
			}
			for _, g := range gs { // nobody may fall far behind
				for {
					g.pull(epoch)
					ahead := int(out.seq) - int(g.seen)
					if g.gone || ahead < 10+int(g.p.rtt.Load()/16000) || ctx.Err() != nil {
						break
					}
					if time.Since(g.moved) > 8*time.Second {
						g.gone = true
					}
					select {
					case <-g.in.bell:
					case <-time.After(5 * time.Millisecond):
					}
				}
			}
			if err := emit(binary.LittleEndian.Uint16(in[:])); err != nil {
				return err
			}
		}
		all('E', nil)
		c.Write([]byte{0xFF, 0xFF})
		epoch++
		// next is either "I have loaded" (one byte, then it waits) or a new start
		b := make([]byte, 12)
		n, err := c.Read(b)
		if err != nil {
			return err
		}
		if n == 1 && b[0] == quadReady {
			all('T', nil)
			for _, g := range gs {
				g.wait(ctx, 'l', 90*time.Second)
			}
			c.Write([]byte{quadReady})
			if _, err := io.ReadFull(c, b[:1]); err != nil || b[0] != quadAck {
				return errors.New("the game stopped while loading")
			}
			all('A', nil)
			n = 0
		}
		first = b[:n]
	}
}

func quadBytes(c io.Reader) ([]byte, error) {
	b := make([]byte, 4)
	if _, err := io.ReadFull(c, b); err != nil {
		return nil, err
	}
	n := binary.LittleEndian.Uint32(b)
	if n > 1<<20 {
		return nil, errors.New("bad settings")
	}
	b = append(b, make([]byte, n)...)
	_, err := io.ReadFull(c, b[4:])
	return b, err
}

// joinQuad runs a fight on everybody else's computer.
func joinQuad(ctx context.Context, p *peer, port int) (*quad, error) {
	ln, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	q := &quad{cancel: cancel, done: make(chan struct{})}
	in, words := newInbox(), make(chan frame, 64)
	sink := func(f frame) {
		if f.kind == 'F' {
			in.packet(f.data, 8)
			return
		}
		select {
		case words <- f:
		case <-ctx.Done():
		}
	}
	fast := func(b []byte) { in.packet(b, 8) }
	p.sink.Store(&sink)
	p.onUDP.Store(&fast)
	go func() {
		defer close(q.done)
		defer cancel()
		defer ln.Close()
		defer context.AfterFunc(ctx, func() { ln.Close() })()
		q.err = quadJoiner(ctx, p, ln, in, words)
		p.sink.Store(nil)
		p.onUDP.Store(nil)
	}()
	return q, nil
}

func quadJoiner(ctx context.Context, p *peer, ln net.Listener, in *inbox, words chan frame) error {
	var c net.Conn
	for {
		var err error
		if c, err = ln.Accept(); err != nil {
			return err
		}
		c.Write([]byte(magic))
		hi := make([]byte, 8)
		c.SetReadDeadline(time.Now().Add(2 * time.Second))
		_, err = io.ReadFull(c, hi)
		c.SetReadDeadline(time.Time{})
		if err == nil && string(hi) == magic {
			break
		}
		c.Close()
	}
	defer c.Close()
	defer context.AfterFunc(ctx, func() { c.Close() })()
	word := func() (frame, error) {
		for {
			select {
			case f := <-words:
				if f.kind == 'X' {
					return f, errors.New("the fight was stopped")
				} else if f.kind != 'E' {
					return f, nil
				}
			case <-p.dead:
				return frame{}, errors.New("the connection dropped")
			case <-ctx.Done():
				return frame{}, ctx.Err()
			}
		}
	}
	f, err := word()
	if err != nil {
		return err
	}
	if f.kind != 'J' || len(f.data) < 4 || int(binary.LittleEndian.Uint32(f.data)) != len(f.data)-4 {
		return errors.New("bad settings")
	}
	c.Write(f.data)
	if _, err := quadBytes(c); err != nil {
		return err
	}
	var start []byte
	for {
		if start == nil {
			f, err := word()
			if err != nil {
				return err
			}
			if f.kind == 'S' {
				start = f.data
			}
		}
		if len(start) != 13 {
			return errors.New("bad start")
		}
		epoch := start[0]
		c.Write(start[1:])
		var b [8]byte
		if _, err := io.ReadFull(c, b[:4]); err != nil {
			return err
		}
		p.game.send('u', nil)
		quit, over := make(chan struct{}), make(chan struct{})
		go func() { // frames for our game
			defer close(over)
			for {
				for {
					f, ok := in.pop(epoch)
					if !ok {
						break
					}
					for i := 1; i < len(f); i++ {
						f[i] &= 127 // a negative number would end the fight
					}
					select {
					case <-quit:
						return
					default:
					}
					if _, err := c.Write(f); err != nil {
						return
					}
				}
				select {
				case <-in.bell:
				case <-quit:
					return
				case <-p.dead:
					c.Close()
					return
				case <-ctx.Done():
					return
				}
			}
		}()
		out := outbox{epoch: epoch, size: 2}
		for {
			if _, err = io.ReadFull(c, b[:2]); err != nil || b[1]&0x80 != 0 {
				break
			}
			if _, err = io.ReadFull(c, b[2:]); err != nil {
				break
			}
			out.add(b[:2:2], []*peer{p}, 'i')
		}
		close(quit)
		if err != nil {
			c.Close()
			<-over
			return err
		}
		<-over
		c.Write([]byte{0xFF, 0xFF})
		// then everybody loads together, or it starts again right away
		if f, err := word(); err != nil {
			return err
		} else if f.kind == 'S' {
			start = f.data
			continue
		}
		c.Write([]byte{quadReady})
		if _, err := io.ReadFull(c, b[:1]); err != nil || b[0] != quadReady {
			return errors.New("the game stopped while loading")
		}
		p.game.send('l', nil)
		if f, err := word(); err != nil || f.kind != 'A' {
			return errors.New("the others stopped while loading")
		}
		c.Write([]byte{quadAck})
		start = nil
	}
}
