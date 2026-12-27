package main

import (
	"encoding/binary"
	"errors"
	"sync"
	"time"

	"github.com/pion/webrtc/v4"
)

// stream turns a reliable ordered WebRTC data channel into framed messages
// (1 byte type + payload). Messages above chunk size are split.
const (
	chunkSize = 16 * 1024
	highWater = 512 << 10 // more would hold up chat and picks behind a download
	maxFrame  = 64 << 20
)

type frame struct {
	kind byte
	data []byte
}

type stream struct {
	dc     *webrtc.DataChannel
	in     chan frame
	closed chan struct{}
	once   sync.Once
	wmu    sync.Mutex
	low    chan struct{}
	part   []byte
}

var errClosed = errors.New("the connection to your friend closed")

func newStream(dc *webrtc.DataChannel) *stream {
	s := &stream{dc: dc, in: make(chan frame, 256), closed: make(chan struct{}), low: make(chan struct{}, 1)}
	dc.SetBufferedAmountLowThreshold(highWater / 4)
	dc.OnBufferedAmountLow(func() {
		select {
		case s.low <- struct{}{}:
		default:
		}
	})
	dc.OnClose(s.close)
	// Runs on the channel's read loop, so blocking here gives back-pressure.
	dc.OnMessage(func(m webrtc.DataChannelMessage) {
		if len(m.Data) < 2 {
			s.close()
			return
		}
		more, kind, body := m.Data[0], m.Data[1], m.Data[2:]
		if len(s.part)+len(body) > maxFrame {
			s.close()
			return
		}
		s.part = append(s.part, body...)
		if more == 1 {
			return
		}
		f := frame{kind, s.part}
		s.part = nil
		select {
		case s.in <- f:
		case <-s.closed:
		}
	})
	return s
}

func (s *stream) close() { s.once.Do(func() { close(s.closed) }) }

func (s *stream) send(kind byte, data []byte) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	for {
		n := min(len(data), chunkSize)
		for s.dc.BufferedAmount() > highWater {
			select {
			case <-s.low:
			case <-s.closed:
				return errClosed
			case <-time.After(200 * time.Millisecond):
			}
		}
		select {
		case <-s.closed:
			return errClosed
		default:
		}
		b := make([]byte, n+2)
		if n < len(data) {
			b[0] = 1
		}
		b[1] = kind
		copy(b[2:], data[:n])
		if err := s.dc.Send(b); err != nil {
			return errClosed
		}
		data = data[n:]
		if len(data) == 0 {
			return nil
		}
	}
}

func (s *stream) recv() (frame, error) {
	select {
	case f := <-s.in:
		return f, nil
	default:
	}
	select {
	case f := <-s.in:
		return f, nil
	case <-s.closed:
		select {
		case f := <-s.in:
			return f, nil
		default:
		}
		return frame{}, errClosed
	}
}

// drain waits until everything queued has left this computer.
func (s *stream) drain(d time.Duration) {
	end := time.Now().Add(d)
	for s.dc.BufferedAmount() > 0 && time.Now().Before(end) {
		time.Sleep(10 * time.Millisecond)
	}
}

func u32(n uint32) []byte { return binary.BigEndian.AppendUint32(nil, n) }
