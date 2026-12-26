package main

// The game's UDP packets travel as RTP over SRTP: still encrypted, but unlike a
// data channel nothing paces, queues or holds them back on a bad link.

import (
	"math"
	"slices"
	"sync/atomic"
	"time"

	"github.com/pion/interceptor"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

const (
	maxMedia = 1180 // bigger packets would be split by the network
	copyGap  = 5 * time.Millisecond
)

type media struct {
	track   *webrtc.TrackLocalStaticRTP
	seq     atomic.Uint32
	id      atomic.Uint32
	heard   atomic.Bool // the other side's media has reached us
	seen    [1024]atomic.Uint32
	history rttHistory
}

func mediaAPI(se webrtc.SettingEngine) (*webrtc.API, error) {
	m := &webrtc.MediaEngine{}
	err := m.RegisterCodec(webrtc.RTPCodecParameters{
		RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2},
		PayloadType:        111,
	}, webrtc.RTPCodecTypeAudio)
	// An empty interceptor list: no reports, buffering or pacing.
	return webrtc.NewAPI(webrtc.WithSettingEngine(se), webrtc.WithMediaEngine(m), webrtc.WithInterceptorRegistry(&interceptor.Registry{})), err
}

func (p *peer) addMedia() error {
	t, err := webrtc.NewTrackLocalStaticRTP(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2}, "g", "g")
	if err != nil {
		return err
	}
	p.media.track = t
	s, err := p.pc.AddTrack(t)
	if err != nil {
		return err
	}
	go func() { // RTCP has to be drained
		b := make([]byte, 1500)
		for {
			if _, _, err := s.Read(b); err != nil {
				return
			}
		}
	}()
	p.pc.OnTrack(func(r *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		for {
			pkt, _, err := r.ReadRTP()
			if err != nil {
				return
			}
			p.media.heard.Store(true)
			// The timestamp carries the message number; drop the second copy.
			id := pkt.Timestamp
			if id == 0 || p.media.seen[id%uint32(len(p.media.seen))].Swap(id) == id {
				continue
			}
			p.receive(pkt.Payload)
		}
	})
	return nil
}

func (p *peer) sendMedia(id uint32, b []byte) {
	p.media.track.WriteRTP(&rtp.Packet{
		Header:  rtp.Header{Version: 2, SequenceNumber: uint16(p.media.seq.Add(1)), Timestamp: id},
		Payload: b,
	})
}

// fast sends b (type byte first) as media, twice so a single loss doesn't matter.
func (p *peer) fast(b []byte) {
	id := p.media.id.Add(1)
	p.sendMedia(id, b)
	c := slices.Clone(b)
	time.AfterFunc(copyGap, func() { p.sendMedia(id, c) })
}

// send picks the path for one game packet or ping.
func (p *peer) send(b []byte) {
	if p.media.heard.Load() && len(b) <= maxMedia {
		p.fast(b)
		return
	}
	p.udp.Send(b)
}

func (p *peer) receive(d []byte) {
	if len(d) < 1 {
		return
	}
	switch d[0] {
	case 0:
		if f := p.onUDP.Load(); f != nil {
			(*f)(d[1:])
		}
	case 1: // ping
		p.send(append([]byte{2}, d[1:]...))
	case 2:
		if len(d) == 9 {
			var t int64
			for _, x := range d[1:] {
				t = t<<8 | int64(x)
			}
			us := (time.Now().UnixNano() - t) / 1000
			p.rtt.Store(us)
			p.media.history.add(us)
		}
	}
}

type rttHistory struct {
	v [32]atomic.Int64
	n atomic.Uint32
}

func (h *rttHistory) add(us int64) { h.v[(h.n.Add(1)-1)%uint32(len(h.v))].Store(us) }

// path is the typical one-way time and its jitter (usual to bad case), in ms.
func (p *peer) path() (oneWay, jitter float64) {
	var s []int64
	for i := range p.media.history.v {
		if x := p.media.history.v[i].Load(); x > 0 {
			s = append(s, x)
		}
	}
	if len(s) == 0 {
		x := float64(p.rtt.Load()) / 2000
		return x, 0
	}
	slices.Sort(s)
	med, high := s[len(s)/2], s[len(s)*9/10]
	return float64(med) / 2000, float64(high-med) / 2000
}

// frameDelay is the input delay for a match over these links (two when relayed):
// the travel time in frames, less one that rollback can predict. Never under
// three: guessing further ahead makes heavy characters stutter when a guess is wrong.
func frameDelay(ps ...*peer) int {
	var ms, jit float64
	for _, p := range ps {
		a, b := p.path()
		ms += a
		jit += b
	}
	if ms == 0 {
		return 3 // not measured yet
	}
	return min(6, max(3, int(math.Ceil((ms+jit)/(1000.0/60)))-1))
}
