package main

import (
	"bytes"
	"encoding/binary"
)

// makeIcon copies a character's two portraits (9000,0 and 9000,1) out of its
// sprite file into a tiny one of the same kind, still compressed as they were.
// It returns nil when there is no portrait it can copy.
func makeIcon(b []byte) (out []byte) {
	defer func() {
		if recover() != nil { // damaged file: an offset pointed outside of it
			out = nil
		}
	}()
	if len(b) < 512 || !bytes.HasPrefix(b, []byte("ElecbyteSpr\x00")) {
		return nil
	}
	if b[15] == 1 {
		return iconV1(b)
	}
	if b[15] == 2 {
		return iconV2(b)
	}
	return nil
}

const maxIcon = 300 << 10

func iconV1(b []byte) []byte {
	le := binary.LittleEndian
	type spr struct{ ofs, size, next, link, same int }
	var all []spr
	n := int(le.Uint32(b[20:]))
	at := int(le.Uint32(b[24:]))
	o := bytes.Clone(b[:512])
	count := 0
	pal := -1 // where the palette in use ends
	pals := map[int]int{}
	have := map[uint16]bool{}
	for i := 0; i < n && at+32 <= len(b) && count < 2; i++ {
		h := b[at:]
		s := spr{ofs: at + 32, size: int(le.Uint32(h[4:])), next: int(le.Uint32(h)), link: int(le.Uint16(h[16:])), same: int(h[18])}
		if s.size > 0 && s.same == 0 {
			pal = s.ofs + s.size
		}
		pals[i] = pal
		all = append(all, s)
		if g, k := le.Uint16(h[12:]), le.Uint16(h[14:]); g == 9000 && k < 2 && !have[k] {
			src, end := s, pal
			if s.size == 0 && s.link < i {
				src, end = all[s.link], pals[s.link]
			}
			if src.size > 128 && end >= 768 {
				data := bytes.Clone(b[src.ofs : src.ofs+src.size])
				if src.same != 0 {
					data = append(append(data, 12), b[end-768:end]...)
				}
				if len(data) < maxIcon {
					have[k] = true
					count++
					next := len(o) + 32 + len(data)
					o = le.AppendUint32(o, uint32(next))
					o = le.AppendUint32(o, uint32(len(data)))
					o = append(o, h[8:16]...) // position, group, number
					o = append(o, make([]byte, 16)...)
					o = append(o, data...)
				}
			}
		}
		if s.next <= at {
			break
		}
		at = s.next
	}
	if count == 0 {
		return nil
	}
	le.PutUint32(o[16:], 1)
	le.PutUint32(o[20:], uint32(count))
	le.PutUint32(o[24:], 512)
	return o
}

func iconV2(b []byte) []byte {
	le := binary.LittleEndian
	sprs, n := int(le.Uint32(b[36:])), int(le.Uint32(b[40:]))
	palTab, np := int(le.Uint32(b[44:])), int(le.Uint32(b[48:]))
	lofs, tofs := int(le.Uint32(b[52:])), int(le.Uint32(b[60:]))
	node := func(i int) []byte { return b[sprs+i*28 : sprs+i*28+28] }
	var found [][]byte
	var datas [][]byte
	have := map[uint16]bool{}
	for i := 0; i < n && len(found) < 2; i++ {
		h := node(i)
		k := le.Uint16(h[2:])
		if le.Uint16(h) != 9000 || k > 1 || have[k] {
			continue
		}
		src := h
		if le.Uint32(h[20:]) == 0 {
			if l := int(le.Uint16(h[12:])); l < i {
				src = node(l)
			}
		}
		at, size := int(le.Uint32(src[16:])), int(le.Uint32(src[20:]))
		if size == 0 || size > maxIcon {
			continue
		}
		if le.Uint16(src[26:])&1 == 0 {
			at += lofs
		} else {
			at += tofs
		}
		c := bytes.Clone(src)
		copy(c[:12], h[:12]) // group, number, size, position
		copy(c[4:8], src[4:8])
		have[k] = true
		found = append(found, c)
		datas = append(datas, b[at:at+size])
	}
	if len(found) == 0 {
		return nil
	}
	o := bytes.Clone(b[:512])
	palAt := len(o)
	o = append(o, make([]byte, 16*len(found))...)
	sprAt := len(o)
	o = append(o, make([]byte, 28*len(found))...)
	dataAt := len(o)
	for i, h := range found {
		p := int(le.Uint16(h[24:]))
		if p < np {
			pn := b[palTab+p*16 : palTab+p*16+16]
			for le.Uint32(pn[12:]) == 0 && int(le.Uint16(pn[6:])) < p {
				p = int(le.Uint16(pn[6:]))
				pn = b[palTab+p*16 : palTab+p*16+16]
			}
			at, size := lofs+int(le.Uint32(pn[8:])), int(le.Uint32(pn[12:]))
			q := o[palAt+i*16 : palAt+i*16+16]
			le.PutUint16(q, 1)
			le.PutUint16(q[2:], uint16(i+1))
			copy(q[4:6], pn[4:6])
			le.PutUint32(q[8:], uint32(len(o)-dataAt))
			le.PutUint32(q[12:], uint32(size))
			o = append(o, b[at:at+size]...)
		}
		le.PutUint16(h[24:], uint16(i))
		le.PutUint16(h[26:], 0)
		le.PutUint32(h[16:], uint32(len(o)-dataAt))
		copy(o[sprAt+i*28:], h)
		o = append(o, datas[i]...)
	}
	le.PutUint32(o[36:], uint32(sprAt))
	le.PutUint32(o[40:], uint32(len(found)))
	le.PutUint32(o[44:], uint32(palAt))
	le.PutUint32(o[48:], uint32(len(found)))
	le.PutUint32(o[52:], uint32(dataAt))
	le.PutUint32(o[56:], uint32(len(o)-dataAt))
	le.PutUint32(o[60:], uint32(len(o)))
	le.PutUint32(o[64:], 0)
	return o
}
