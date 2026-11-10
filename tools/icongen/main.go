//go:build ignore

// icongen draws ui/icon.svg at the sizes Windows asks for, so the exe's icon, the .ico file and the PNG master all come from the
// one drawing the window already uses.
//
//	go run tools/icongen/main.go        (from the repository root)
//
// It writes three files:
//
//	docs/brand/icon-512.png     the master image, for avatars and web pages
//	docs/brand/diskscout.ico    the same drawing at 16 to 256 px
//	rsrc_windows_amd64.syso     a resource object the Go linker picks up by its name when it builds for windows/amd64; it is what
//	                            gives DiskScout.exe its icon in Explorer and on the taskbar
//
// Only rounded rectangles are understood, which is all icon.svg uses. Anything else in the drawing stops the run with an error
// instead of being silently left out.
package main

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"image"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

var sizes = []int{16, 24, 32, 48, 64, 128, 256}

const (
	samples      = 8      // sub-samples per pixel along each axis, for smooth edges
	masterSize   = 512    // the PNG master
	pngFromSize  = 256    // frames this big are stored as PNG; smaller ones as plain bitmaps, which every Windows version reads
	langEnglish  = 0x0409 // language ID written on each resource
	rtIcon       = 3
	rtGroupIcon  = 14
	relAmd64Addr = 0x0003 // IMAGE_REL_AMD64_ADDR32NB: an address relative to the image base
)

type rect struct {
	x, y, w, h, rx float64
	r, g, b        float64 // 0 to 255
	op             float64
}

// contains reports whether the point is inside the rounded rectangle.
func (s rect) contains(px, py float64) bool {
	dx := math.Max(math.Abs(px-(s.x+s.w/2))-(s.w/2-s.rx), 0)
	dy := math.Max(math.Abs(py-(s.y+s.h/2))-(s.h/2-s.rx), 0)
	return dx*dx+dy*dy <= s.rx*s.rx
}

// parseSVG reads the viewBox size and the rectangles, in drawing order.
func parseSVG(r io.Reader) (box float64, shapes []rect, err error) {
	dec := xml.NewDecoder(r)
	for {
		tok, e := dec.Token()
		if e == io.EOF {
			break
		}
		if e != nil {
			return 0, nil, e
		}
		el, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		attr := map[string]string{}
		for _, a := range el.Attr {
			attr[a.Name.Local] = a.Value
		}
		num := func(name string, def float64) (float64, error) {
			v, has := attr[name]
			if !has {
				return def, nil
			}
			return strconv.ParseFloat(v, 64)
		}
		switch el.Name.Local {
		case "svg":
			f := strings.Fields(attr["viewBox"])
			if len(f) != 4 || f[0] != "0" || f[1] != "0" || f[2] != f[3] {
				return 0, nil, fmt.Errorf("viewBox %q: expected a square starting at 0 0", attr["viewBox"])
			}
			if box, err = strconv.ParseFloat(f[2], 64); err != nil {
				return 0, nil, err
			}
		case "rect":
			var s rect
			for _, f := range []struct {
				name string
				to   *float64
				def  float64
			}{{"x", &s.x, 0}, {"y", &s.y, 0}, {"width", &s.w, 0}, {"height", &s.h, 0}, {"rx", &s.rx, 0}, {"opacity", &s.op, 1}} {
				if *f.to, err = num(f.name, f.def); err != nil {
					return 0, nil, fmt.Errorf("rect %s: %w", f.name, err)
				}
			}
			if ry, has := attr["ry"]; has && ry != attr["rx"] {
				return 0, nil, fmt.Errorf("rect with ry %q different from rx %q is not supported", ry, attr["rx"])
			}
			s.rx = math.Min(s.rx, math.Min(s.w, s.h)/2)
			hex := strings.TrimPrefix(attr["fill"], "#")
			v, perr := strconv.ParseUint(hex, 16, 32)
			if len(hex) != 6 || perr != nil {
				return 0, nil, fmt.Errorf("rect fill %q: expected #rrggbb", attr["fill"])
			}
			s.r, s.g, s.b = float64(v>>16&255), float64(v>>8&255), float64(v&255)
			shapes = append(shapes, s)
		default:
			return 0, nil, fmt.Errorf("<%s> is not supported: icongen only draws rectangles", el.Name.Local)
		}
	}
	if box == 0 || len(shapes) == 0 {
		return 0, nil, fmt.Errorf("no <svg> with a viewBox and rectangles found")
	}
	return box, shapes, nil
}

// render draws the shapes at size x size, averaging samples x samples points per pixel.
func render(box float64, shapes []rect, size int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	k := box / float64(size)
	for py := 0; py < size; py++ {
		for px := 0; px < size; px++ {
			var sr, sg, sb, sa float64
			for sy := 0; sy < samples; sy++ {
				for sx := 0; sx < samples; sx++ {
					x := (float64(px) + (float64(sx)+0.5)/samples) * k
					y := (float64(py) + (float64(sy)+0.5)/samples) * k
					var r, g, b, a float64 // premultiplied
					for _, s := range shapes {
						if s.contains(x, y) {
							r = s.r*s.op + r*(1-s.op)
							g = s.g*s.op + g*(1-s.op)
							b = s.b*s.op + b*(1-s.op)
							a = s.op + a*(1-s.op)
						}
					}
					sr, sg, sb, sa = sr+r, sg+g, sb+b, sa+a
				}
			}
			n := float64(samples * samples)
			o := img.PixOffset(px, py)
			if sa > 0 {
				img.Pix[o], img.Pix[o+1], img.Pix[o+2] = uint8(math.Round(sr/sa)), uint8(math.Round(sg/sa)), uint8(math.Round(sb/sa))
				img.Pix[o+3] = uint8(math.Round(sa / n * 255))
			}
		}
	}
	return img
}

type frame struct {
	size int
	data []byte // the image as stored in an .ico: PNG for the largest, a bitmap with an empty mask for the rest
}

func pngBytes(img *image.NRGBA) []byte {
	var b bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&b, img); err != nil {
		panic(err)
	}
	return b.Bytes()
}

// dibBytes is a 32-bit bitmap the way an icon stores it: a header with twice the height (the second half being the mask), the
// rows bottom to top as BGRA, then a mask that stays empty because the alpha channel does the cutting-out.
func dibBytes(img *image.NRGBA) []byte {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	var b bytes.Buffer
	binary.Write(&b, binary.LittleEndian, struct {
		Size                     uint32
		Width, Height            int32
		Planes, Bits             uint16
		Compression, SizeImage   uint32
		XPixelsPerM, YPixelsPerM int32
		ColorsUsed, ColorsImp    uint32
	}{40, int32(w), int32(h * 2), 1, 32, 0, 0, 0, 0, 0, 0})
	for y := h - 1; y >= 0; y-- {
		for x := 0; x < w; x++ {
			c := img.NRGBAAt(x, y)
			b.Write([]byte{c.B, c.G, c.R, c.A})
		}
	}
	b.Write(make([]byte, (w+31)/32*4*h))
	return b.Bytes()
}

func dim(size int) byte { // an icon directory stores 256 as 0
	if size >= 256 {
		return 0
	}
	return byte(size)
}

func icoFile(frames []frame) []byte {
	le := binary.LittleEndian
	var b bytes.Buffer
	binary.Write(&b, le, [3]uint16{0, 1, uint16(len(frames))})
	off := 6 + 16*len(frames)
	for _, f := range frames {
		b.Write([]byte{dim(f.size), dim(f.size), 0, 0})
		binary.Write(&b, le, struct {
			Planes, Bits  uint16
			Bytes, Offset uint32
		}{1, 32, uint32(len(f.data)), uint32(off)})
		off += len(f.data)
	}
	for _, f := range frames {
		b.Write(f.data)
	}
	return b.Bytes()
}

// groupIcon is the RT_GROUP_ICON resource: like an .ico directory, but each entry names the RT_ICON resource that holds the image.
func groupIcon(frames []frame) []byte {
	le := binary.LittleEndian
	var b bytes.Buffer
	binary.Write(&b, le, [3]uint16{0, 1, uint16(len(frames))})
	for i, f := range frames {
		b.Write([]byte{dim(f.size), dim(f.size), 0, 0})
		binary.Write(&b, le, struct {
			Planes, Bits uint16
			Bytes        uint32
			ID           uint16
		}{1, 32, uint32(len(f.data)), uint16(i + 1)})
	}
	return b.Bytes()
}

// sysoFile builds a COFF object with one .rsrc section: the resource tree (type, then name, then language) followed by the
// images. Each leaf stores where its data lives as an offset, and a relocation turns that into an address when the linker places
// the section.
func sysoFile(frames []frame) []byte {
	le := binary.LittleEndian
	n := len(frames)
	const dirSize, entSize, leafSize, langDirSize = 16, 8, 16, 16 + 8
	iconDir := dirSize + 2*entSize
	groupDir := iconDir + dirSize + n*entSize
	langDirs := groupDir + dirSize + entSize // n image directories, then the group's
	leaves := langDirs + (n+1)*langDirSize
	blobsAt := leaves + (n+1)*leafSize

	blobs := make([][]byte, 0, n+1)
	for _, f := range frames {
		blobs = append(blobs, f.data)
	}
	blobs = append(blobs, groupIcon(frames))
	offs, pos := make([]int, len(blobs)), blobsAt
	for i, bl := range blobs {
		pos = (pos + 7) &^ 7
		offs[i] = pos
		pos += len(bl)
	}
	sec := make([]byte, pos)
	for i, bl := range blobs {
		copy(sec[offs[i]:], bl)
	}

	const sub = 1 << 31 // an entry's offset points at another directory instead of a leaf
	dir := func(at, entries int, ids, targets []uint32) {
		le.PutUint16(sec[at+14:], uint16(entries))
		for i := range ids {
			le.PutUint32(sec[at+dirSize+i*entSize:], ids[i])
			le.PutUint32(sec[at+dirSize+i*entSize+4:], targets[i])
		}
	}
	dir(0, 2, []uint32{rtIcon, rtGroupIcon}, []uint32{sub | uint32(iconDir), sub | uint32(groupDir)})
	ids, targets := make([]uint32, n), make([]uint32, n)
	for i := range ids {
		ids[i], targets[i] = uint32(i+1), sub|uint32(langDirs+i*langDirSize)
	}
	dir(iconDir, n, ids, targets)
	dir(groupDir, 1, []uint32{1}, []uint32{sub | uint32(langDirs+n*langDirSize)})
	for i := 0; i <= n; i++ {
		dir(langDirs+i*langDirSize, 1, []uint32{langEnglish}, []uint32{uint32(leaves + i*leafSize)})
		le.PutUint32(sec[leaves+i*leafSize:], uint32(offs[i])) // data address, made absolute by the relocation below
		le.PutUint32(sec[leaves+i*leafSize+4:], uint32(len(blobs[i])))
	}

	const fileHdr, secHdr, relocSize = 20, 40, 10
	symAt := fileHdr + secHdr + len(sec) + (n+1)*relocSize
	var b bytes.Buffer
	binary.Write(&b, le, struct { // the COFF file header: AMD64, one section, one symbol
		Machine, Sections          uint16
		Time, SymTable, SymCount   uint32
		OptionalSize, Characterist uint16
	}{0x8664, 1, 0, uint32(symAt), 1, 0, 0})
	b.WriteString(".rsrc\x00\x00\x00")
	binary.Write(&b, le, struct {
		VirtualSize, VirtualAddress, RawSize, RawAt, RelocAt, LinesAt uint32
		Relocs, Lines                                                 uint16
		Characteristics                                               uint32
	}{0, 0, uint32(len(sec)), fileHdr + secHdr, uint32(fileHdr + secHdr + len(sec)), 0, uint16(n + 1), 0, 0x40000040}) // initialised data, readable
	b.Write(sec)
	for i := 0; i <= n; i++ {
		binary.Write(&b, le, struct {
			At, Symbol uint32
			Type       uint16
		}{uint32(leaves + i*leafSize), 0, relAmd64Addr})
	}
	b.WriteString(".rsrc\x00\x00\x00") // the one symbol, naming the start of the section, that every relocation refers to
	binary.Write(&b, le, struct {
		Value   uint32
		Section int16
		Type    uint16
		Class   uint8
		Aux     uint8
	}{0, 1, 0, 3, 0})
	binary.Write(&b, le, uint32(4)) // an empty string table
	return b.Bytes()
}

func write(path string, data []byte) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		fail(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		fail(err)
	}
	fmt.Printf("wrote %-28s %6d bytes\n", path, len(data))
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "icongen:", err)
	os.Exit(1)
}

func main() {
	if _, err := os.Stat("go.mod"); err != nil {
		fail(fmt.Errorf("run this from the repository root: go run tools/icongen/main.go"))
	}
	f, err := os.Open("ui/icon.svg")
	if err != nil {
		fail(err)
	}
	box, shapes, err := parseSVG(f)
	f.Close()
	if err != nil {
		fail(fmt.Errorf("ui/icon.svg: %w", err))
	}

	var frames []frame
	for _, s := range sizes {
		img := render(box, shapes, s)
		data := dibBytes(img)
		if s >= pngFromSize {
			data = pngBytes(img)
		}
		frames = append(frames, frame{s, data})
	}
	write("docs/brand/icon-512.png", pngBytes(render(box, shapes, masterSize)))
	write("docs/brand/diskscout.ico", icoFile(frames))
	write("rsrc_windows_amd64.syso", sysoFile(frames))
}
