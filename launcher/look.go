package main

import (
	"bytes"
	"embed"
	"encoding/binary"
	"fmt"
	"image/png"
	"io/fs"
	"path"
	"strings"
)

//go:embed art/9100_*.png
var boxes embed.FS

//go:embed menu2.ttf
var smallTTF []byte

// gridCells is how many portraits the character select needs room for. It is
// set from the roster before a copy of the game is built, so both players match.
var gridCells = 14

// grid picks columns, rows and box size for a strip along the bottom.
func grid(n int) (cols, rows, size int) {
	for _, g := range [][3]int{{7, 2, 84}, {10, 2, 84}, {14, 2, 78}, {18, 2, 62}, {20, 3, 54}, {24, 4, 44}, {30, 5, 34}} {
		cols, rows, size = g[0], g[1], g[2]
		if n <= cols*rows {
			return
		}
	}
	return cols, (n + cols - 1) / cols, max(12, 200/((n+cols-1)/cols)-4)
}

// selectLook is the character select: big fighters left and right, boxes below.
func selectLook() map[string]string {
	c, r, s := grid(gridCells)
	const gap = 6
	sc := fmt.Sprintf("%.3f,%.3f", float64(s)/100, float64(s)/100)
	y := 508 + (200-(r*(s+gap)-gap))/2
	m := map[string]string{
		"rows": fmt.Sprint(r), "columns": fmt.Sprint(c), "showemptyboxes": "1", "moveoveremptyboxes": "0",
		"pos": fmt.Sprintf("%d,%d", (1280-c*(s+gap)+gap)/2, y), "cell.size": fmt.Sprintf("%d,%d", s, s), "cell.spacing": fmt.Sprint(gap),
		"cell.bg.spr": "9100,0", "cell.bg.scale": sc, "cell.random.scale": sc, "portrait.scale": sc, "portrait.loading.scale": sc, "cell.slot.scale": sc,
		"title.font": "11,0,0", "title.offset": "640,58",
		"stage.pos": "640,452", "stage.font": "12,0,0", "stage.active.font": "12,0,0", "stage.active2.font": "12,0,0, 255,190,120", "stage.done.font": "12,0,0",
		"stage.portrait.window": "521, 312, 759, 410", "record.offset": "640, 700",
		"p1.face.offset": "270, 462", "p2.face.offset": "1010, 462", "p1.face.scale": "0.95,0.95", "p2.face.scale": "0.95,0.95",
		"p1.face.window": "0,0, 520,500", "p2.face.window": "760,0, 1280,500",
		"p1.face.random.offset": "270, 330", "p2.face.random.offset": "1010, 330", "p1.face.loading.offset": "270, 330", "p2.face.loading.offset": "1010, 330",
		"p1.name.offset": "60,494", "p2.name.offset": "1220,494", "p1.name.font": "11,0,1", "p2.name.font": "11,0,-1", "p1.name.spacing": "0,-40", "p2.name.spacing": "0,-40",
		"p1.cursor.startcell": "0,0", "p2.cursor.startcell": fmt.Sprintf("0,%d", min(1, c-1)),
		"p1.teammenu.pos": "80,130", "p2.teammenu.pos": "1200,130",
	}
	for i, p := range []string{"p1", "p2"} {
		m[p+".cursor.active.spr"], m[p+".cursor.done.spr"] = fmt.Sprintf("9100,%d", i+1), fmt.Sprintf("9100,%d", i+3)
		m[p+".cursor.active.scale"], m[p+".cursor.done.scale"] = sc, sc
		al, x, col := "1", "0", "255,150,90"
		pal, num := "400,494", "110,0"
		if i == 1 {
			al, col = "-1", "110,210,255"
			pal, num = "880,494", "-110,0"
		}
		m[p+".palmenu.pos"], m[p+".palmenu.bg.scale"] = pal, "0,0"
		m[p+".palmenu.text.offset"], m[p+".palmenu.number.offset"] = "0,0", num
		m[p+".palmenu.text.font"], m[p+".palmenu.number.font"] = "11,0,"+al+", "+col, "11,0,0"
		for _, t := range []string{"selftitle", "enemytitle"} {
			m[p+".teammenu."+t+".font"], m[p+".teammenu."+t+".offset"], m[p+".teammenu."+t+".scale"] = "11,0,"+al, x+",20", "1,1"
		}
		m[p+".teammenu.item.font"] = "11,0," + al + ", 214,210,230"
		m[p+".teammenu.item.active.font"] = "11,0," + al + ", " + col
		m[p+".teammenu.item.active2.font"] = "11,0," + al + ", 255,255,255"
		// the slanted second portrait is not used
		for _, t := range []string{"", ".random", ".loading"} {
			m[p+".face2"+t+".scale"] = "0,0"
		}
	}
	for i := 3; i <= 8; i++ {
		m[fmt.Sprintf("p%d.cursor.active.scale", i)], m[fmt.Sprintf("p%d.cursor.done.scale", i)] = sc, sc
	}
	return m
}

// dropSelect is true for stock lines that only make sense with the old slanted grid.
func dropSelect(k string) bool {
	if strings.HasPrefix(k, "cell.*-") || k == "p1.cursor.active.anim" || k == "p2.cursor.active.anim" {
		return true
	}
	return strings.Contains(k, "teammenu.") && (strings.HasSuffix(k, ".projection") || strings.HasSuffix(k, "angle") || strings.HasSuffix(k, ".focallength"))
}

const selectBG = `[SelectBG Scene]
type = normal
spriteno = 10,5
layerno = 0
start = -640,0`

func fontDef(name, file string, size int) string {
	return fmt.Sprintf("[FNT v2]\r\nfntversion = 2,00\r\nname = \"%s\"\r\n\r\n[Def]\r\nType = truetype\r\nSize = 13,%d\r\nSpacing = 1,1\r\nOffset = 0,0\r\nFile = %s\r\nBlend = 1\r\n", name, size, file)
}

// addBoxes appends our portrait boxes and cursors to the screenpack's sprite file (SFF v2).
func addBoxes(b []byte) ([]byte, error) {
	if len(b) < 512 || !bytes.HasPrefix(b, []byte("ElecbyteSpr\x00")) || b[15] != 2 {
		return nil, fmt.Errorf("unexpected sprite file")
	}
	le := binary.LittleEndian
	first, n, lofs := le.Uint32(b[36:]), le.Uint32(b[40:]), le.Uint32(b[52:])
	if int(first)+int(n)*28 > len(b) {
		return nil, fmt.Errorf("damaged sprite file")
	}
	o := bytes.Clone(b)
	table := bytes.Clone(b[first : first+n*28])
	fsList, err := fs.Glob(boxes, "art/*.png")
	if err != nil {
		return nil, err
	}
	for _, f := range fsList {
		d, _ := boxes.ReadFile(f)
		c, err := png.DecodeConfig(bytes.NewReader(d))
		if err != nil {
			return nil, err
		}
		var g, i uint16
		if _, err := fmt.Sscanf(path.Base(f), "%d_%d.png", &g, &i); err != nil {
			return nil, err
		}
		pos := uint32(len(o)) - lofs
		o = le.AppendUint32(o, uint32(c.Width*c.Height*4))
		o = append(o, d...)
		for _, v := range []uint16{g, i, uint16(c.Width), uint16(c.Height), 0, 0, 0} {
			table = le.AppendUint16(table, v)
		}
		table = append(table, 12, 32)
		table = le.AppendUint32(table, pos)
		table = le.AppendUint32(table, uint32(len(d)+4))
		table = append(table, 0, 0, 0, 0)
		n++
	}
	le.PutUint32(o[36:], uint32(len(o)))
	le.PutUint32(o[40:], n)
	return append(o, table...), nil
}

// swapFont moves every screen from the stock chrome lettering (fonts 3 and 4) to ours.
func swapFont(l string) string {
	k, v, ok := strings.Cut(l, "=")
	if !ok || !strings.HasSuffix(strings.TrimSpace(k), ".font") {
		return l
	}
	n, rest, ok := strings.Cut(strings.TrimSpace(v), ",")
	if n = strings.TrimSpace(n); ok && (n == "3" || n == "4") {
		b, tail, _ := strings.Cut(rest, ",")
		_ = b // the stock fonts have colour banks, a truetype font has only one
		return strings.TrimRight(k, " ") + " = 11,0," + tail
	}
	return l
}
