package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/logging"
	"github.com/pion/webrtc/v4"
)

type peer struct {
	pc        *webrtc.PeerConnection
	ctl, game *stream
	udp       *webrtc.DataChannel // fallback for the media path
	media     media
	files     chan frame    // file traffic, once a lobby is reading the line
	calledOff bool          // the other side ended the download ahead
	halt      chan struct{} // we end it
	dead      chan struct{}
	deadOnce  sync.Once
	rtt       atomic.Int64 // microseconds
	onUDP     atomic.Pointer[func([]byte)]
	sink      atomic.Pointer[func(frame)]
}

func (p *peer) kill() {
	p.deadOnce.Do(func() {
		close(p.dead)
		if p.ctl != nil {
			p.ctl.close()
		}
		if p.game != nil {
			p.game.close()
		}
		go p.pc.Close()
	})
}

func (p *peer) nextFile() (frame, error) {
	select {
	case f := <-p.files:
		if f.kind == 0 || f.kind == 'Z' {
			p.calledOff = f.kind == 'Z'
			return f, errCancelled
		}
		return f, nil
	case <-p.halt:
		return frame{}, errCancelled
	case <-p.dead:
		return frame{}, errors.New("The other player's game closed.")
	}
}

// errCancelled: the other player left while a King of the Hill fight was being set up.
var errCancelled = errors.New("cancelled")

var errNoRoute = errors.New("no route")

func newPeer(stun []string) (*peer, chan error, error) {
	cfg := webrtc.Configuration{}
	if len(stun) > 0 {
		cfg.ICEServers = []webrtc.ICEServer{{URLs: stun}}
	}
	var se webrtc.SettingEngine
	se.SetICETimeouts(6*time.Second, 15*time.Second, 1*time.Second)
	se.SetICEMulticastDNSMode(ice.MulticastDNSModeDisabled)
	se.LoggerFactory = &logging.DefaultLoggerFactory{Writer: io.Discard, DefaultLogLevel: logging.LogLevelDisabled}
	if os.Getenv("PION_LOG_DEBUG") != "" {
		se.LoggerFactory = logging.NewDefaultLoggerFactory()
	}
	se.SetSCTPMaxReceiveBufferSize(8 << 20)
	// The stock settings crawl (0.5 MB/s at 50 ms) as soon as one packet in 200
	// is lost. These were five times faster at 20 Mbit and no worse at 5.
	se.SetSCTPMinCwnd(128 << 10)
	se.SetSCTPCwndCAStep(32 << 10)
	se.SetSCTPFastRtxWnd(512 << 10)
	se.SetSCTPRTOMax(2 * time.Second)
	api, err := mediaAPI(se)
	if err != nil {
		return nil, nil, err
	}
	pc, err := api.NewPeerConnection(cfg)
	if err != nil {
		return nil, nil, err
	}
	p := &peer{pc: pc, dead: make(chan struct{})}
	yes, no, id0, id1, id2, zero := true, false, uint16(0), uint16(1), uint16(2), uint16(0)
	up := make(chan error, 4)
	var left atomic.Int32
	left.Store(3)
	open := func() {
		if left.Add(-1) == 0 {
			up <- nil
		}
	}
	c, err := pc.CreateDataChannel("ctl", &webrtc.DataChannelInit{Negotiated: &yes, ID: &id0})
	if err != nil {
		return nil, nil, err
	}
	g, err := pc.CreateDataChannel("game", &webrtc.DataChannelInit{Negotiated: &yes, ID: &id1})
	if err != nil {
		return nil, nil, err
	}
	u, err := pc.CreateDataChannel("udp", &webrtc.DataChannelInit{Negotiated: &yes, ID: &id2, Ordered: &no, MaxRetransmits: &zero})
	if err != nil {
		return nil, nil, err
	}
	p.ctl, p.game, p.udp = newStream(c), newStream(g), u
	c.OnOpen(open)
	g.OnOpen(open)
	u.OnOpen(open)
	u.OnMessage(func(m webrtc.DataChannelMessage) { p.receive(m.Data) })
	if err := p.addMedia(); err != nil {
		pc.Close()
		return nil, nil, err
	}
	pc.OnConnectionStateChange(func(s webrtc.PeerConnectionState) {
		if s == webrtc.PeerConnectionStateFailed || s == webrtc.PeerConnectionStateClosed {
			select {
			case up <- errNoRoute:
			default:
			}
			go p.kill()
		}
	})
	return p, up, nil
}

func (p *peer) pinger() {
	t := time.NewTicker(250 * time.Millisecond)
	defer t.Stop()
	for {
		n := time.Now().UnixNano()
		b := []byte{1}
		for i := 7; i >= 0; i-- {
			b = append(b, byte(n>>(8*i)))
		}
		p.send(b)
		if !p.media.heard.Load() {
			p.fast(b) // lets the other side know media gets through
		}
		select {
		case <-p.dead:
			return
		case <-t.C:
		}
	}
}

// localSDP waits for address discovery (max 5 s) and returns the description.
func (p *peer) localSDP(d webrtc.SessionDescription) (string, error) {
	done := webrtc.GatheringCompletePromise(p.pc)
	if err := p.pc.SetLocalDescription(d); err != nil {
		return "", err
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
	}
	b, err := json.Marshal(p.pc.LocalDescription())
	return string(b), err
}

func (p *peer) remote(s string) error {
	var d webrtc.SessionDescription
	if err := json.Unmarshal([]byte(s), &d); err != nil {
		return err
	}
	return p.pc.SetRemoteDescription(d)
}

func waitUp(ctx context.Context, p *peer, up chan error) error {
	select {
	case err := <-up:
		if err != nil {
			return err
		}
		go p.pinger()
		go p.route()
		return nil
	case <-time.After(25 * time.Second):
		return errNoRoute
	case <-ctx.Done():
		return ctx.Err()
	}
}

func hostAccept(ctx context.Context, b *board, stun []string, in <-chan note, say func(string)) (*peer, error) {
	for n := range in {
		if n.Kind != "hello" {
			continue
		}
		say("Someone is joining...")
		p, up, err := newPeer(stun)
		if err != nil {
			return nil, err
		}
		o, err := p.pc.CreateOffer(nil)
		if err != nil {
			return nil, err
		}
		s, err := p.localSDP(o)
		if err != nil {
			return nil, err
		}
		if err := b.post(ctx, note{To: n.From, Kind: "offer", SDP: s}); err != nil {
			p.kill()
			return nil, err
		}
		ok := false
		wait := time.After(20 * time.Second)
	loop:
		for {
			select {
			case a, open := <-in:
				if !open {
					break loop
				}
				if a.Kind == "answer" && a.From == n.From {
					ok = p.remote(a.SDP) == nil
					break loop
				}
			case <-wait:
				break loop
			}
		}
		if ok {
			if err = waitUp(ctx, p, up); err == nil {
				return p, nil
			}
		}
		p.kill()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		say("That try didn't work. Still waiting...")
	}
	return nil, ctx.Err()
}

func guestConnect(ctx context.Context, b *board, stun []string, say func(string)) (*peer, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ready := make(chan struct{})
	in := b.listen(ctx, func() { close(ready) })
	select {
	case <-ready:
	case <-time.After(20 * time.Second):
		return nil, fmt.Errorf("can't reach the meeting service (%s). Check your internet", b.base)
	}
	sawHost := false
	for try := 1; try <= 3; try++ {
		if err := b.post(ctx, note{Kind: "hello"}); err != nil {
			return nil, err
		}
		wait := time.After(20 * time.Second)
		var offer *note
		for offer == nil {
			select {
			case n, open := <-in:
				if !open {
					return nil, ctx.Err()
				}
				if n.Kind == "offer" && n.To == b.me {
					offer = &n
				}
				continue
			case <-wait:
			}
			break
		}
		if offer == nil {
			say("No answer from that room yet, trying again...")
			continue
		}
		sawHost = true
		say("Found the room! Connecting...")
		p, up, err := newPeer(stun)
		if err != nil {
			return nil, err
		}
		if err = p.remote(offer.SDP); err == nil {
			var a webrtc.SessionDescription
			if a, err = p.pc.CreateAnswer(nil); err == nil {
				var s string
				if s, err = p.localSDP(a); err == nil {
					if err = b.post(ctx, note{To: offer.From, Kind: "answer", SDP: s}); err == nil {
						if err = waitUp(ctx, p, up); err == nil {
							return p, nil
						}
					}
				}
			}
		}
		p.kill()
		if try < 3 {
			say("That try didn't work, trying again...")
		}
	}
	if !sawHost {
		return nil, errors.New("nobody answered with that code. Check the code, and that your friend's window is still open and says it's waiting")
	}
	return nil, errNoRoute
}

func describeRoute(p *peer) string {
	s := p.pc.SCTP()
	if s == nil || s.Transport() == nil || s.Transport().ICETransport() == nil {
		return ""
	}
	cp, err := s.Transport().ICETransport().GetSelectedCandidatePair()
	if err != nil || cp == nil {
		return ""
	}
	return strings.ToLower(cp.Local.Typ.String() + "/" + cp.Remote.Typ.String())
}

// route hands game traffic to whatever match (or relay) is running right now.
func (p *peer) route() {
	for {
		f, err := p.game.recv()
		if err != nil {
			return
		}
		if h := p.sink.Load(); h != nil {
			(*h)(f)
		}
	}
}

// relay passes one match between two friends through the room owner's computer.
func relay(a, b *peer) func() {
	join := func(x, y *peer) {
		h := func(f frame) { y.game.send(f.kind, f.data) }
		u := func(d []byte) { y.send(append([]byte{0}, d...)) }
		x.sink.Store(&h)
		x.onUDP.Store(&u)
	}
	join(a, b)
	join(b, a)
	return func() {
		for _, p := range []*peer{a, b} {
			p.sink.Store(nil)
			p.onUDP.Store(nil)
		}
	}
}
