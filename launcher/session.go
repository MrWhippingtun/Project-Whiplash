package main

import (
	"bytes"
	"compress/flate"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"crypto/sha256"
	"encoding/hex"
)

func pack(v any) []byte {
	j, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	var b bytes.Buffer
	w, _ := flate.NewWriter(&b, 6)
	w.Write(j)
	w.Close()
	return b.Bytes()
}

func unpack(b []byte, v any) error {
	j, err := io.ReadAll(io.LimitReader(flate.NewReader(bytes.NewReader(b)), 256<<20))
	if err != nil {
		return err
	}
	return json.Unmarshal(j, v)
}

func (a *app) scriptsHash() (string, error) {
	h := sha256.New()
	fs, _ := filepath.Glob(filepath.Join(a.base, "external", "script", "*.lua"))
	sort.Strings(fs)
	for _, f := range fs {
		b, err := os.ReadFile(f)
		if err != nil {
			return "", err
		}
		b = bytes.ReplaceAll(b, []byte("\r"), nil)
		fmt.Fprintf(h, "%s %d\n", strings.ToLower(filepath.Base(f)), len(b))
		h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func expect(s *stream, kind byte) (frame, error) {
	f, err := s.recv()
	if err != nil {
		return f, err
	}
	if f.kind != kind {
		return f, fmt.Errorf("unexpected message %q (are you both using the same Play Online?)", f.kind)
	}
	return f, nil
}

func (a *app) cached(h string) string { return filepath.Join(a.cache, h[:2], h) }

func (a *app) view(m manifest, src func(string) string) fileView {
	v := fileView{}
	for k := range m {
		v.list = append(v.list, k)
	}
	sort.Strings(v.list)
	v.has = func(p string) bool { _, ok := m[strings.ToLower(p)]; return ok }
	v.read = func(p string) string {
		e, ok := m[strings.ToLower(p)]
		if !ok || e.S > 8<<20 {
			return ""
		}
		b, _ := os.ReadFile(src(e.H))
		return string(b)
	}
	return v
}

// transfer downloads what's missing while sending what the friend is missing.
func (a *app) transfer(p *peer, plan map[string]planned, have func(string) bool, small bool, own map[string]string, from func() (frame, error), step func(got, total, sent, sendTotal int64)) error {
	if from == nil {
		from = p.ctl.recv
	}
	core, extra := missing(plan, have)
	type item struct {
		size int64
		name string
	}
	need := map[string]item{}
	var asks []string
	var total int64
	for _, w := range append([]want{core}, extra...) {
		for _, x := range w.files {
			if small && isSnd(x.P) {
				need[x.H+liteMark] = item{x.S, w.name}
				asks = append(asks, x.H+liteMark)
				total += x.S / 7 // about
				continue
			}
			need[x.H] = item{x.S, w.name}
			asks = append(asks, x.H)
			total += x.S
		}
	}
	allowed := map[string]bool{}
	for _, x := range plan {
		allowed[x.H] = true
		if isSnd(x.P) {
			allowed[x.H+liteMark] = true
		}
	}
	file := func(h string) (string, error) { // what we send for a request
		h, lite := strings.CutSuffix(h, liteMark)
		if lite {
			return a.smallSnd(h, own[h])
		}
		return own[h], nil
	}
	if err := p.ctl.send('G', pack(asks)); err != nil {
		return err
	}
	var sent, sendTotal atomic.Int64
	var halt atomic.Bool
	serving := false
	sendErr := make(chan error, 1)
	serve := func(hashes []string) {
		sendErr <- func() error {
			for _, h := range hashes {
				if halt.Load() {
					return errCancelled
				}
				name, err := file(h)
				if err != nil {
					return fmt.Errorf("can't read a file your friend needs: %w", err)
				}
				f, err := os.Open(name)
				if err != nil {
					return fmt.Errorf("can't read a file your friend needs: %w", err)
				}
				if err := p.ctl.send('H', []byte(h)); err != nil {
					f.Close()
					return err
				}
				buf := make([]byte, 128<<10)
				for {
					if halt.Load() {
						f.Close()
						return errCancelled
					}
					n, err := f.Read(buf)
					if n > 0 {
						if e := p.ctl.send('D', buf[:n]); e != nil {
							f.Close()
							return e
						}
						sent.Add(int64(n))
					}
					if err == io.EOF {
						break
					}
					if err != nil {
						f.Close()
						return err
					}
				}
				f.Close()
				if err := p.ctl.send('E', []byte{1}); err != nil {
					return err
				}
			}
			return nil
		}()
	}
	defer func() { // nothing of this may arrive after we said we stopped
		if halt.Store(true); serving {
			<-sendErr
		}
	}()
	var got int64
	done, theyDone, served := false, false, false
	var cur *os.File
	var curHash string
	var curLeft int64
	sum := sha256.New()
	defer func() {
		if cur != nil {
			cur.Close()
			os.Remove(cur.Name())
		}
	}()
	frames := make(chan frame, 64)
	recvErr := make(chan error, 1)
	quit := make(chan struct{})
	defer close(quit)
	go func() {
		for {
			f, err := from()
			if err != nil {
				recvErr <- err
				return
			}
			select {
			case frames <- f:
			case <-quit:
				return
			}
			if f.kind == 'F' { // the friend's last message of this step
				return
			}
		}
	}()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		if !done && len(need) == 0 && cur == nil && served {
			done = true
			if err := p.ctl.send('F', []byte{1}); err != nil {
				return err
			}
		}
		if done && theyDone {
			return nil
		}
		select {
		case err := <-recvErr:
			return err
		case err := <-sendErr:
			serving = false
			if err != nil {
				return err
			}
			served = true
		case <-tick.C:
			name := ""
			if cur != nil {
				name = need[curHash].name
			}
			if step != nil {
				step(got, total, sent.Load(), sendTotal.Load())
			} else {
				a.progress(name, got, total, sent.Load(), sendTotal.Load())
			}
		case f := <-frames:
			switch f.kind {
			case 'G':
				var hs []string
				if err := unpack(f.data, &hs); err != nil {
					return err
				}
				uniq := map[string]bool{}
				var out []string
				for _, h := range hs { // only files both agreed to share
					if own[strings.TrimSuffix(h, liteMark)] == "" || !allowed[h] {
						return errors.New("your friend asked for a file that isn't part of the game")
					}
					if !uniq[h] {
						uniq[h] = true
						out = append(out, h)
						if st, err := os.Stat(own[strings.TrimSuffix(h, liteMark)]); err == nil {
							n := st.Size()
							if strings.HasSuffix(h, liteMark) {
								n /= 7
							}
							sendTotal.Add(n)
						}
					}
				}
				if serving || served {
					return errors.New("bad file request")
				}
				serving = true
				go serve(out)
			case 'H':
				h := string(f.data)
				it, ok := need[h]
				if !ok || cur != nil {
					return errors.New("your friend sent a file nobody asked for")
				}
				dir := filepath.Dir(a.cached(strings.TrimSuffix(h, liteMark)))
				if err := os.MkdirAll(dir, 0o755); err != nil {
					return err
				}
				var err error
				if cur, err = os.CreateTemp(dir, "part-*"); err != nil {
					return err
				}
				curHash, curLeft = h, it.size
				sum.Reset()
			case 'D':
				if cur == nil || int64(len(f.data)) > curLeft {
					return errors.New("a download came through broken. Try again")
				}
				if _, err := cur.Write(f.data); err != nil {
					return fmt.Errorf("can't save the download (is the disk full?): %w", err)
				}
				sum.Write(f.data)
				curLeft -= int64(len(f.data))
				got += int64(len(f.data))
			case 'E':
				if cur == nil {
					return errors.New("a download came through broken. Try again")
				}
				n := cur.Name()
				if err := cur.Close(); err != nil {
					return err
				}
				cur = nil
				if h, lite := strings.CutSuffix(curHash, liteMark); lite {
					if err := a.saveLite(h, n); err != nil {
						os.Remove(n)
						return err
					}
					delete(need, curHash)
					continue
				}
				if curLeft != 0 || hex.EncodeToString(sum.Sum(nil)) != curHash {
					os.Remove(n)
					return errors.New("a file changed while it was being sent. Try again")
				}
				if err := os.Rename(n, a.cached(curHash)); err != nil {
					return err
				}
				delete(need, curHash)
			case 'F':
				theyDone = true
			default:
				return fmt.Errorf("unexpected message %q", f.kind)
			}
		}
	}
}

type out struct {
	from string
	data []byte
}

// build makes a ready-to-run copy of the game in dir: hard links to files you
// already have (no extra disk space) plus generated ones. Your folder is only read.
func (a *app) build(dir string, plan manifest, src func(string) string, extra map[string]out) error {
	want := map[string]out{} // relative path -> source
	low := map[string]bool{}
	for k := range extra {
		low[strings.ToLower(k)] = true
	}
	for k, x := range plan {
		if low[k] {
			continue
		}
		from := src(x.H)
		if strings.HasPrefix(k, "data/") && strings.HasSuffix(k, ".def") {
			b, err := os.ReadFile(from)
			if err != nil {
				return err
			}
			if n := menuEdit(k, scrub(b)); !bytes.Equal(n, b) {
				want[x.P] = out{data: n}
				continue
			}
		}
		if k == "data/ikemen1/system.sff" {
			b, err := os.ReadFile(from)
			if err != nil {
				return err
			}
			if b, err = addBoxes(b); err == nil {
				want[x.P] = out{data: b}
				continue
			}
		}
		want[x.P] = out{from: from}
	}
	local := []string{a.exe}
	for _, pat := range []string{"lib/*", "*.dll", "external/*", "external/script/*", "external/icons/*", "external/shaders/*"} {
		fs, _ := filepath.Glob(filepath.Join(a.base, filepath.FromSlash(pat)))
		for _, f := range fs {
			if st, err := os.Stat(f); err == nil && st.Mode().IsRegular() {
				rel, _ := filepath.Rel(a.base, f)
				local = append(local, filepath.ToSlash(rel))
			}
		}
	}
	for _, l := range local {
		want[l] = out{from: filepath.Join(a.base, filepath.FromSlash(l))}
	}
	for k, o := range extra {
		want[k] = o
	}

	keep := map[string]bool{}
	for k := range want {
		keep[strings.ToLower(k)] = true
	}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		rel = strings.ToLower(filepath.ToSlash(rel))
		if d.IsDir() {
			if rel == "save" || rel == "debug" {
				return filepath.SkipDir
			}
			return nil
		}
		if !keep[rel] {
			return os.Remove(p)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("can't tidy the online copy (is the game still open?): %w", err)
	}
	for rel, w := range want {
		dst := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if w.from == "" {
			if b, err := os.ReadFile(dst); err == nil && bytes.Equal(b, w.data) {
				continue
			}
			os.Remove(dst) // never write through a link into your own files
			if err := os.WriteFile(dst, w.data, 0o644); err != nil {
				return err
			}
			continue
		}
		if err := place(w.from, dst); err != nil {
			return fmt.Errorf("can't prepare %s: %w", rel, err)
		}
	}
	for _, d := range []string{"save/replays", "save/logs", "sound", "video", "external/mods"} {
		os.MkdirAll(filepath.Join(dir, filepath.FromSlash(d)), 0o755)
	}
	return nil
}

func place(from, dst string) error {
	fi, err := os.Stat(from)
	if err != nil {
		return err
	}
	if di, err := os.Stat(dst); err == nil {
		if os.SameFile(fi, di) {
			return nil
		}
		if di.Size() == fi.Size() && di.ModTime().Equal(fi.ModTime()) {
			return nil // an earlier copy of the same file
		}
		if err := os.Remove(dst); err != nil {
			return err
		}
	}
	if os.Link(from, dst) == nil {
		return nil
	}
	// drives without hard links (SD cards, exFAT) get a normal copy
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	o, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err = io.Copy(o, in); err != nil {
		o.Close()
		return err
	}
	if err := o.Close(); err != nil {
		return err
	}
	return os.Chtimes(dst, fi.ModTime(), fi.ModTime())
}
