package pdf

import (
	"encoding/binary"
	"slices"
)

// Keep glyph IDs stable for Identity-H, hmtx, composite references and ToUnicode.
// Unused glyphs share the next glyph's offset and occupy no glyf bytes.
func subsetTrueType(font *embeddedFont) ([]byte, bool) {
	tables := font.parsed.tables
	head, maxp, loca, glyf := tables["head"], tables["maxp"], tables["loca"], tables["glyf"]
	be := binary.BigEndian
	if len(head) < 54 || len(maxp) < 6 || len(tables["OS/2"]) < 10 || be.Uint16(tables["OS/2"][8:])&0x100 != 0 {
		return nil, false
	}
	for _, tag := range []string{"fvar", "CBDT", "EBDT", "sbix", "SVG ", "CFF ", "CFF2"} {
		if _, ok := tables[tag]; ok {
			return nil, false
		}
	}
	n := int(be.Uint16(maxp[4:]))
	format := be.Uint16(head[50:])
	if n == 0 || format > 1 || len(loca) < (n+1)*(2+2*int(format)) {
		return nil, false
	}
	offsets := make([]int, n+1)
	for i := range offsets {
		if format == 0 {
			offsets[i] = 2 * int(be.Uint16(loca[2*i:]))
		} else {
			offsets[i] = int(be.Uint32(loca[4*i:]))
		}
		if offsets[i] < 0 || offsets[i] > len(glyf) || (i > 0 && offsets[i] < offsets[i-1]) {
			return nil, false
		}
	}
	keep := make([]bool, n)
	queue := []int{0}
	keep[0] = true
	add := func(id int) bool {
		if id >= n {
			return false
		}
		if !keep[id] {
			queue = append(queue, id)
			keep[id] = true
		}
		return true
	}
	for id := range font.usedGlyphs {
		if !add(int(id)) {
			return nil, false
		}
	}
	for i := 0; i < len(queue); i++ {
		id := queue[i]
		g := glyf[offsets[id]:offsets[id+1]]
		if len(g) == 0 {
			continue
		}
		if len(g) < 10 {
			return nil, false
		}
		if int16(be.Uint16(g)) >= 0 {
			continue
		}
		// Composite records have variable-width arguments and optional transforms.
		for pos := 10; ; {
			if pos+4 > len(g) || !add(int(be.Uint16(g[pos+2:]))) {
				return nil, false
			}
			flags := be.Uint16(g[pos:])
			pos += 6
			if flags&1 != 0 {
				pos += 2
			}
			switch {
			case flags&8 != 0:
				pos += 2
			case flags&64 != 0:
				pos += 4
			case flags&128 != 0:
				pos += 8
			}
			if pos > len(g) {
				return nil, false
			}
			if flags&32 == 0 {
				break
			}
		}
	}
	index := make([]byte, (n+1)*(2+2*int(format)))
	var outlines []byte
	for i := 0; i <= n; i++ {
		if format == 0 {
			be.PutUint16(index[i*2:], uint16(len(outlines)/2))
		} else {
			be.PutUint32(index[i*4:], uint32(len(outlines)))
		}
		if i < n && keep[i] {
			outlines = append(outlines, glyf[offsets[i]:offsets[i+1]]...)
		}
	}
	// Bound the rebuilt directory even if several input records alias one table.
	tags := make([]string, 0, len(tables))
	for tag := range tables {
		if tag != "DSIG" {
			tags = append(tags, tag)
		}
	}
	slices.Sort(tags)
	if len(tags) > 4095 {
		return nil, false
	}
	out := make([]byte, 12+16*len(tags))
	copy(out, font.data[:4])
	be.PutUint16(out[4:], uint16(len(tags)))
	power, selector := 1, 0
	for power*2 <= len(tags) {
		power *= 2
		selector++
	}
	be.PutUint16(out[6:], uint16(power*16))
	be.PutUint16(out[8:], uint16(selector))
	be.PutUint16(out[10:], uint16((len(tags)-power)*16))
	adjustment := 0
	for i, tag := range tags {
		data := tables[tag]
		switch tag {
		case "glyf":
			data = outlines
		case "loca":
			data = index
		case "head":
			adjustment = len(out) + 8
		}
		if len(data) > len(font.data)-len(out) {
			return nil, false
		}
		start := len(out)
		out = append(out, data...)
		for len(out)%4 != 0 {
			out = append(out, 0)
		}
		if tag == "head" {
			clear(out[adjustment : adjustment+4])
		}
		rec := out[12+16*i:]
		copy(rec, tag)
		be.PutUint32(rec[4:], fontChecksum(out[start:]))
		be.PutUint32(rec[8:], uint32(start))
		be.PutUint32(rec[12:], uint32(len(data)))
	}
	be.PutUint32(out[adjustment:], 0xb1b0afba-fontChecksum(out))
	return out, true
}

func fontChecksum(data []byte) uint32 {
	var sum uint32
	for len(data) >= 4 {
		sum += binary.BigEndian.Uint32(data)
		data = data[4:]
	}
	return sum
}

// PDF subset tags must be unique within the document.
func subsetTag(index int) string {
	tag := []byte("AAAAAA+")
	for i := 5; i >= 0; i-- {
		tag[i] += byte(index % 26)
		index /= 26
	}
	return string(tag)
}
