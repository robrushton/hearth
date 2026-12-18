//go:build ignore

// Writes rsrc_windows_amd64.syso: a COFF object holding a Windows icon
// resource, which the Go linker puts into hearth-server.exe so Explorer, the
// taskbar and the console window show the Hearth flame.
//
//	cd backend && go run winres/gen.go ../desktop/build/icon.ico rsrc_windows_amd64.syso
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
)

const (
	rtIcon      = 3
	rtGroupIcon = 14
	langEnUS    = 0x0409
)

type resource struct {
	typ, id uint32
	data    []byte
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: go run winres/gen.go <icon.ico> <out.syso>")
		os.Exit(2)
	}
	ico, err := os.ReadFile(os.Args[1])
	check(err)
	res := iconResources(ico)
	check(os.WriteFile(os.Args[2], coff(res), 0o644))
	fmt.Printf("wrote %s (%d images)\n", os.Args[2], len(res)-1)
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// iconResources splits an .ico into one RT_ICON per image plus the
// RT_GROUP_ICON directory that lists them.
func iconResources(ico []byte) []resource {
	le := binary.LittleEndian
	if len(ico) < 6 || le.Uint16(ico[2:]) != 1 {
		check(fmt.Errorf("not an .ico file"))
	}
	n := int(le.Uint16(ico[4:]))
	var group bytes.Buffer
	binary.Write(&group, le, [3]uint16{0, 1, uint16(n)})
	var out []resource
	for i := 0; i < n; i++ {
		e := ico[6+16*i : 6+16*(i+1)]
		size, off := le.Uint32(e[8:]), le.Uint32(e[12:])
		if int(off+size) > len(ico) {
			check(fmt.Errorf("icon image %d runs past the end of the file", i))
		}
		group.Write(e[:12]) // width, height, colours, reserved, planes, bit count, size
		binary.Write(&group, le, uint16(i+1))
		out = append(out, resource{rtIcon, uint32(i + 1), ico[off : off+size]})
	}
	return append(out, resource{rtGroupIcon, 1, group.Bytes()})
}

// coff lays out a .rsrc section (type → id → language → data) in an object
// file. Data addresses are relative to the section; relocations make the
// linker turn them into image addresses.
func coff(res []resource) []byte {
	le := binary.LittleEndian
	types := map[uint32][]resource{}
	var order []uint32
	for _, r := range res {
		if _, ok := types[r.typ]; !ok {
			order = append(order, r.typ)
		}
		types[r.typ] = append(types[r.typ], r)
	}
	if len(order) == 2 && order[0] > order[1] { // entries must be sorted by id
		order[0], order[1] = order[1], order[0]
	}
	dirSize := func(entries int) int { return 16 + 8*entries }

	// Offsets: root dir, then each type dir, then each language dir, then data entries, then data.
	off := dirSize(len(order))
	typeDir := map[uint32]int{}
	for _, t := range order {
		typeDir[t] = off
		off += dirSize(len(types[t]))
	}
	langDir := make([]int, len(res))
	dataEntry := make([]int, len(res))
	idx := map[*resource]int{}
	k := 0
	for _, t := range order {
		for i := range types[t] {
			idx[&types[t][i]] = k
			langDir[k] = off
			off += dirSize(1)
			k++
		}
	}
	for i := range res {
		dataEntry[i] = off
		off += 16
	}
	dataAt := make([]int, len(res))
	k = 0
	for _, t := range order {
		for range types[t] {
			off = (off + 7) &^ 7
			dataAt[k] = off
			off += len(types[t][dataIndex(types[t], k, idx, t)].data)
			k++
		}
	}
	sec := make([]byte, (off+7)&^7)
	dir := func(at, entries int) int {
		le.PutUint16(sec[at+14:], uint16(entries)) // id entries; the rest stays zero
		return at + 16
	}
	var relocs []uint32
	p := dir(0, len(order))
	for _, t := range order {
		le.PutUint32(sec[p:], t)
		le.PutUint32(sec[p+4:], 0x80000000|uint32(typeDir[t]))
		p += 8
	}
	k = 0
	for _, t := range order {
		q := dir(typeDir[t], len(types[t]))
		for i := range types[t] {
			r := &types[t][i]
			le.PutUint32(sec[q:], r.id)
			le.PutUint32(sec[q+4:], 0x80000000|uint32(langDir[k]))
			q += 8
			l := dir(langDir[k], 1)
			le.PutUint32(sec[l:], langEnUS)
			le.PutUint32(sec[l+4:], uint32(dataEntry[k]))
			d := dataEntry[k]
			le.PutUint32(sec[d:], uint32(dataAt[k])) // RVA, relocated by the linker
			le.PutUint32(sec[d+4:], uint32(len(r.data)))
			relocs = append(relocs, uint32(d))
			copy(sec[dataAt[k]:], r.data)
			k++
		}
	}

	// File: header, one section header, raw data, relocations, one symbol, string table.
	const hdr, secHdr = 20, 40
	rawAt := hdr + secHdr
	relAt := rawAt + len(sec)
	symAt := relAt + 10*len(relocs)
	var f bytes.Buffer
	binary.Write(&f, le, struct {
		Machine                      uint16
		Sections                     uint16
		Time, SymbolTable, Symbols   uint32
		OptionalHeader, Characterist uint16
	}{0x8664, 1, 0, uint32(symAt), 1, 0, 0})
	binary.Write(&f, le, struct {
		Name                                 [8]byte
		VirtualSize, VirtualAddress, RawSize uint32
		RawAt, RelocAt, LineAt               uint32
		Relocs, Lines                        uint16
		Characteristics                      uint32
	}{[8]byte{'.', 'r', 's', 'r', 'c'}, 0, 0, uint32(len(sec)), uint32(rawAt), uint32(relAt), 0, uint16(len(relocs)), 0,
		0x40000040}) // initialized data, readable
	f.Write(sec)
	for _, r := range relocs {
		binary.Write(&f, le, struct {
			At, Symbol uint32
			Type       uint16
		}{r, 0, 3}) // IMAGE_REL_AMD64_ADDR32NB against the section symbol
	}
	binary.Write(&f, le, struct {
		Name       [8]byte
		Value      uint32
		Section    int16
		Type       uint16
		Class, Aux uint8
	}{[8]byte{'.', 'r', 's', 'r', 'c'}, 0, 1, 0, 3, 0}) // static
	binary.Write(&f, le, uint32(4)) // empty string table
	return f.Bytes()
}

// dataIndex finds which resource of type t has running number k.
func dataIndex(list []resource, k int, idx map[*resource]int, _ uint32) int {
	for i := range list {
		if idx[&list[i]] == k {
			return i
		}
	}
	panic("resource not found")
}
