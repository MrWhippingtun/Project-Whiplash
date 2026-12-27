package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// More than half of a character is usually its sounds, and they don't change
// the fight. So the other player gets a small version: one channel, up to about
// 24 kHz, four bits a sample (IMA ADPCM). It is asked for as "<hash>~" and kept
// next to where the full file would be.

const (
	sndMagic  = "ElecbyteSnd\x00"
	liteMagic = "WHIPSND1"
	liteMark  = "~"
	maxSnd    = 512 << 20
)

func (a *app) litePath(h string) string { return a.cached(h) + ".lite" }

func isSnd(p string) bool { return strings.HasSuffix(strings.ToLower(p), ".snd") }

var imaStep = [89]int{7, 8, 9, 10, 11, 12, 13, 14, 16, 17, 19, 21, 23, 25, 28, 31, 34, 37, 41, 45, 50, 55, 60, 66, 73, 80, 88, 97, 107, 118, 130, 143, 157, 173, 190, 209, 230, 253, 279, 307, 337, 371, 408, 449, 494, 544, 598, 658, 724, 796, 876, 963, 1060, 1166, 1282, 1411, 1552, 1707, 1878, 2066, 2272, 2499, 2749, 3024, 3327, 3660, 4026, 4428, 4871, 5358, 5894, 6484, 7132, 7845, 8630, 9493, 10442, 11487, 12635, 13899, 15289, 16818, 18500, 20350, 22385, 24623, 27086, 29794, 32767}
var imaMove = [8]int{-1, -1, -1, -1, 2, 4, 6, 8}

type ima struct{ at, step int }

func (s *ima) decode(n byte) int16 {
	k := imaStep[s.step]
	d := k >> 3
	if n&4 != 0 {
		d += k
	}
	if n&2 != 0 {
		d += k >> 1
	}
	if n&1 != 0 {
		d += k >> 2
	}
	if n&8 != 0 {
		d = -d
	}
	s.at = max(-32768, min(32767, s.at+d))
	s.step = max(0, min(88, s.step+imaMove[n&7]))
	return int16(s.at)
}

func (s *ima) encode(v int16) byte {
	d, n := int(v)-s.at, byte(0)
	if d < 0 {
		n, d = 8, -d
	}
	k := imaStep[s.step]
	for _, b := range []byte{4, 2, 1} {
		if d >= k {
			n |= b
			d -= k
		}
		k >>= 1
	}
	s.decode(n)
	return n
}

// wavMono reads a plain WAV as one channel of 16 bits.
func wavMono(b []byte) (rate int, pcm []int16, ok bool) {
	if len(b) < 12 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return
	}
	var ch, bits, form int
	for p := 12; p+8 <= len(b); {
		id, n := string(b[p:p+4]), int(binary.LittleEndian.Uint32(b[p+4:]))
		body := b[p+8:]
		if n < 0 || n > len(body) {
			n = len(body)
		}
		switch id {
		case "fmt ":
			if n < 16 {
				return
			}
			form, ch = int(binary.LittleEndian.Uint16(body)), int(binary.LittleEndian.Uint16(body[2:]))
			rate, bits = int(binary.LittleEndian.Uint32(body[4:])), int(binary.LittleEndian.Uint16(body[14:]))
		case "data":
			if (form != 1 && form != 0xFFFE) || ch < 1 || ch > 2 || bits != 8 && bits != 16 && bits != 24 || rate < 1000 || rate > 200000 {
				return
			}
			w := bits / 8
			size := w * ch
			pcm = make([]int16, 0, n/size)
			for i := 0; i+size <= n; i += size {
				sum := 0
				for c := 0; c < ch; c++ {
					q := body[i+c*w:]
					switch w {
					case 1:
						sum += (int(q[0]) - 128) << 8
					case 2:
						sum += int(int16(binary.LittleEndian.Uint16(q)))
					case 3:
						sum += int(int16(binary.LittleEndian.Uint16(q[1:])))
					}
				}
				pcm = append(pcm, int16(sum/ch))
			}
			return rate, pcm, true
		}
		p += 8 + n + n&1
	}
	return
}

type sndItem struct {
	group, num int32
	data       []byte
}

func readSnd(b []byte) (l []sndItem, err error) {
	bad := errors.New("not a sound file")
	if len(b) < 24 || string(b[:12]) != sndMagic {
		return nil, bad
	}
	n, at := binary.LittleEndian.Uint32(b[16:]), int64(binary.LittleEndian.Uint32(b[20:]))
	for i := uint32(0); i < n && i < 100000; i++ {
		if at < 0 || at+16 > int64(len(b)) {
			break // the engine stops here as well
		}
		h := b[at:]
		size := int64(binary.LittleEndian.Uint32(h[4:]))
		size = min(size, int64(len(b))-at-16)
		l = append(l, sndItem{int32(binary.LittleEndian.Uint32(h[8:])), int32(binary.LittleEndian.Uint32(h[12:])), b[at+16 : at+16+size]})
		at = int64(binary.LittleEndian.Uint32(h))
	}
	return l, nil
}

// shrinkSnd makes the small version of a .snd file.
func shrinkSnd(b []byte) ([]byte, error) {
	l, err := readSnd(b)
	if err != nil {
		return nil, err
	}
	o := binary.LittleEndian.AppendUint32([]byte(liteMagic), uint32(len(l)))
	for _, x := range l {
		o = binary.LittleEndian.AppendUint32(o, uint32(x.group))
		o = binary.LittleEndian.AppendUint32(o, uint32(x.num))
		rate, pcm, ok := wavMono(x.data)
		if !ok { // as it is
			o = binary.LittleEndian.AppendUint32(o, 0)
			o = binary.LittleEndian.AppendUint32(o, uint32(len(x.data)))
			o = append(o, x.data...)
			continue
		}
		for rate >= 32000 {
			for i := 0; i+1 < len(pcm); i += 2 {
				pcm[i/2] = int16((int(pcm[i]) + int(pcm[i+1])) / 2)
			}
			pcm, rate = pcm[:len(pcm)/2], rate/2
		}
		o = binary.LittleEndian.AppendUint32(o, uint32(rate))
		o = binary.LittleEndian.AppendUint32(o, uint32(len(pcm)))
		var s ima
		for i := 0; i < len(pcm); i += 2 {
			n := s.encode(pcm[i])
			if i+1 < len(pcm) {
				n |= s.encode(pcm[i+1]) << 4
			}
			o = append(o, n)
		}
	}
	return o, nil
}

// growSnd turns the small version back into a .snd the engine can read. It
// comes from another player, so every number in it is checked.
func growSnd(b []byte) ([]byte, error) {
	bad := errors.New("a download came through broken. Try again")
	if len(b) < 12 || string(b[:8]) != liteMagic {
		return nil, bad
	}
	n := binary.LittleEndian.Uint32(b[8:])
	b = b[12:]
	if n > 100000 {
		return nil, bad
	}
	o := make([]byte, 512)
	copy(o, sndMagic)
	o[14] = 4
	binary.LittleEndian.PutUint32(o[16:], n)
	binary.LittleEndian.PutUint32(o[20:], 512)
	for i := uint32(0); i < n; i++ {
		if len(b) < 16 {
			return nil, bad
		}
		id, rate, count := b[:8], binary.LittleEndian.Uint32(b[8:]), int64(binary.LittleEndian.Uint32(b[12:]))
		b = b[16:]
		size, body := count, count
		if rate != 0 {
			size, body = 44+2*count, (count+1)/2
		}
		if rate > 200000 || body > int64(len(b)) || int64(len(o))+size > maxSnd {
			return nil, bad
		}
		at := len(o)
		o = binary.LittleEndian.AppendUint32(o, uint32(int64(at)+16+size))
		o = binary.LittleEndian.AppendUint32(o, uint32(size))
		o = append(o, id...)
		if rate == 0 {
			o = append(o, b[:body]...)
		} else {
			le := binary.LittleEndian
			o = le.AppendUint32(append(o, "RIFF"...), uint32(36+2*count))
			o = le.AppendUint32(append(o, "WAVEfmt "...), 16)
			o = le.AppendUint16(le.AppendUint16(o, 1), 1)
			o = le.AppendUint32(le.AppendUint32(o, rate), 2*rate)
			o = le.AppendUint16(le.AppendUint16(o, 2), 16)
			o = le.AppendUint32(append(o, "data"...), uint32(2*count))
			var s ima
			for k := int64(0); k < count; k++ {
				o = le.AppendUint16(o, uint16(s.decode(b[k/2]>>(4*(k&1))&15)))
			}
		}
		b = b[body:]
	}
	return o, nil
}

// smallSnd is the small version of a sound file as a file, made only once.
func (a *app) smallSnd(h, from string) (string, error) {
	to := filepath.Join(a.cache, "small", h)
	if exists(to) {
		return to, nil
	}
	b, err := os.ReadFile(from)
	if err != nil {
		return "", err
	}
	if b, err = shrinkSnd(b); err != nil {
		return "", err
	}
	os.MkdirAll(filepath.Dir(to), 0o755)
	f, err := os.CreateTemp(filepath.Dir(to), "part-*") // two friends may want it at once
	if err != nil {
		return "", err
	}
	_, err = f.Write(b)
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(f.Name(), to)
	}
	if err != nil {
		os.Remove(f.Name())
		if exists(to) {
			err = nil
		}
	}
	return to, err
}

// saveLite keeps a small version that arrived.
func (a *app) saveLite(h, from string) error {
	b, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	if b, err = growSnd(bytes.Clone(b)); err != nil {
		return err
	}
	if err := os.WriteFile(from, b, 0o644); err != nil {
		return err
	}
	return os.Rename(from, a.litePath(h))
}
