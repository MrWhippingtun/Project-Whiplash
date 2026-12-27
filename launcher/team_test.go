package main

import (
	"encoding/binary"
	"testing"
)

func TestSeating(t *testing.T) {
	a, b, c, d := &member{name: "a"}, &member{name: "b"}, &member{name: "c"}, &member{name: "d"}
	line := []*member{a, b, c}
	s := seating{a}
	s.add(b)
	s.add(c)
	if s != (seating{a, b, c, nil}) {
		t.Fatal(s)
	}
	mates := func(m *member, line []*member) map[*member]bool {
		seen := map[*member]bool{}
		for i := 0; i < 6; i++ {
			s.next(m, line)
			if s[0] != a {
				t.Fatal("the owner isn't player 1")
			}
			for _, x := range line {
				if s.find(x) < 0 {
					t.Fatal("somebody lost their place")
				}
			}
			seen[s[s.find(m)^2]] = true
		}
		return seen
	}
	for _, m := range line {
		if n := len(mates(m, line)); n != 3 { // two people and a bot
			t.Error(m.name, "can only choose", n)
		}
	}
	s.add(d)
	for _, m := range append(line, d) {
		if got := mates(m, append(line, d)); len(got) != 3 || got[nil] {
			t.Error(m.name, got)
		}
	}
}

func TestQuadPack(t *testing.T) {
	in := [4]uint16{0x1FFF, 0x2AAA, 0x3FFF, 1}
	f := quadPack(in)
	if binary.LittleEndian.Uint16(f[:]) != in[0] {
		t.Error("player 1", f)
	}
	for i := 0; i < 8; i += 2 {
		if f[i+1] > 127 {
			t.Error("a negative number ends the fight", f)
		}
	}
	for i := 1; i < 4; i++ {
		if g := uint16(f[2*i]) + 128*uint16(f[2*i+1]); g != in[i] || f[2*i] > 127 {
			t.Error(i, g, in[i])
		}
	}
}

func TestInbox(t *testing.T) {
	var o outbox
	o.size, o.epoch = 2, 1
	q := newInbox()
	for i := byte(0); i < 20; i++ {
		o.add([]byte{i, 0}, nil, 'i')
		if i%5 == 4 { // four of five lost
			q.packet(append([]byte{1, 0, 0, 0, i}, o.past...), 2)
		}
	}
	for i := byte(0); i < 20; i++ {
		if b, ok := q.pop(1); !ok || b[0] != i {
			t.Fatal(i, b, ok)
		}
	}
	if _, ok := q.pop(1); ok {
		t.Error("too many")
	}
}
