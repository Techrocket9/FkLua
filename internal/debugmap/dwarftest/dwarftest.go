// Package dwarftest builds wasm modules carrying DWARF of a test's choosing.
//
// The paths a debug map must never ship are the ones a real toolchain writes on
// a developer's machine, and a test cannot commit those: a fixture built here
// would carry this machine's. So the module is assembled by hand with invented
// paths, which also reaches the machines this repository does not build on.
package dwarftest

import (
	"bytes"
	"encoding/binary"
)

// Unit is one compilation unit.
type Unit struct {
	Name, CompDir, Producer string
	Funcs                   []Func
}

// Func is one subprogram, and one empty wasm function unless NoCode.
type Func struct {
	// Name is the DW_AT_name and the name-section name both.
	Name string
	// File and Line are where it was declared, spelled as the toolchain would.
	File string
	Line int
	// Export is what the wasm function is exported as, if anything.
	Export string
	// NoCode is a subprogram every call of which was inlined away: declared in
	// DWARF, with no function of its own.
	NoCode bool
	// LineTable leaves the declaration attributes out, as rustc does at
	// debug = "line-tables-only", so that only the line program knows.
	LineTable bool
}

const (
	addressSize = 4
	lineVersion = 4

	formAddr      = 0x01
	formString    = 0x08
	formUdata     = 0x0f
	formSecOffset = 0x17
)

const (
	abbrevUnit = 1 + iota
	abbrevCode
	abbrevCodeLineTable
	abbrevNoCode
)

// Module encodes the units as one wasm binary.
func Module(units ...Unit) []byte {
	var types, funcs, exports, code, names, info, line bytes.Buffer

	count, exported := 0, 0
	for _, u := range units {
		cu := unitDIE(u, line.Len())
		var files []string
		var rows []row
		for _, f := range u.Funcs {
			files = append(files, f.File)
			file := len(files)
			if f.NoCode {
				uleb(cu, abbrevNoCode)
				str(cu, f.Name)
				uleb(cu, file)
				uleb(cu, f.Line)
				continue
			}
			// Every body is the three bytes "size 2, no locals, end", behind a
			// one-byte count, so the Nth starts here in the code payload.
			low := uint32(2 + 3*count)
			if f.LineTable {
				uleb(cu, abbrevCodeLineTable)
				str(cu, f.Name)
				binary.Write(cu, binary.LittleEndian, low)
			} else {
				uleb(cu, abbrevCode)
				str(cu, f.Name)
				binary.Write(cu, binary.LittleEndian, low)
				uleb(cu, file)
				uleb(cu, f.Line)
			}
			rows = append(rows, row{low, file, f.Line})

			uleb(&names, count)
			str8(&names, f.Name)
			if f.Export != "" {
				str8(&exports, f.Export)
				exports.WriteByte(0)
				uleb(&exports, count)
				exported++
			}
			funcs.WriteByte(0)
			code.Write([]byte{2, 0x00, 0x0b})
			count++
		}
		cu.WriteByte(0)
		sized(&info, cu.Bytes())
		sized(&line, lineProgram(files, rows))
	}
	types.Write([]byte{1, 0x60, 0, 0})

	var out bytes.Buffer
	out.WriteString("\x00asm\x01\x00\x00\x00")
	section(&out, 1, types.Bytes())
	section(&out, 3, counted(count, funcs.Bytes()))
	section(&out, 7, counted(exported, exports.Bytes()))
	section(&out, 10, counted(count, code.Bytes()))

	var nameSec bytes.Buffer
	section(&nameSec, 1, counted(count, names.Bytes()))
	custom(&out, "name", nameSec.Bytes())
	custom(&out, ".debug_abbrev", abbrevs())
	custom(&out, ".debug_info", info.Bytes())
	custom(&out, ".debug_line", line.Bytes())
	return out.Bytes()
}

// unitDIE opens a unit: its header after the length, and its own entry.
func unitDIE(u Unit, lineOffset int) *bytes.Buffer {
	b := &bytes.Buffer{}
	binary.Write(b, binary.LittleEndian, uint16(lineVersion))
	binary.Write(b, binary.LittleEndian, uint32(0)) // the one abbreviation table
	b.WriteByte(addressSize)
	uleb(b, abbrevUnit)
	str(b, u.Name)
	str(b, u.CompDir)
	str(b, u.Producer)
	binary.Write(b, binary.LittleEndian, uint32(lineOffset))
	return b
}

func abbrevs() []byte {
	const (
		tagUnit, tagSubprogram                      = 0x11, 0x2e
		atName, atStmtList, atLowPC, atCompDir      = 0x03, 0x10, 0x11, 0x1b
		atProducer, atDeclFile, atDeclLine          = 0x25, 0x3a, 0x3b
		childrenNo, childrenYes                byte = 0, 1
	)
	b := &bytes.Buffer{}
	entry := func(code, tag int, children byte, attrs ...int) {
		uleb(b, code)
		uleb(b, tag)
		b.WriteByte(children)
		for _, a := range append(attrs, 0, 0) {
			uleb(b, a)
		}
	}
	entry(abbrevUnit, tagUnit, childrenYes, atName, formString,
		atCompDir, formString, atProducer, formString, atStmtList, formSecOffset)
	entry(abbrevCode, tagSubprogram, childrenNo, atName, formString,
		atLowPC, formAddr, atDeclFile, formUdata, atDeclLine, formUdata)
	entry(abbrevCodeLineTable, tagSubprogram, childrenNo, atName, formString,
		atLowPC, formAddr)
	entry(abbrevNoCode, tagSubprogram, childrenNo, atName, formString,
		atDeclFile, formUdata, atDeclLine, formUdata)
	b.WriteByte(0)
	return b.Bytes()
}

type row struct {
	low        uint32
	file, line int
}

// lineProgram is a version 4 program, one sequence per function.
func lineProgram(files []string, rows []row) []byte {
	header := &bytes.Buffer{}
	header.Write([]byte{1, 1, 1}) // instruction length, max ops, is_stmt
	header.WriteByte(0xfb)        // line base, -5
	header.Write([]byte{14, 13})  // line range, opcode base
	header.Write([]byte{0, 1, 1, 1, 1, 0, 0, 0, 1, 0, 0, 1})
	header.WriteByte(0) // no include directories
	for _, f := range files {
		str(header, f)
		header.Write([]byte{0, 0, 0})
	}
	header.WriteByte(0)

	b := &bytes.Buffer{}
	binary.Write(b, binary.LittleEndian, uint16(lineVersion))
	sized(b, header.Bytes())
	for _, r := range rows {
		b.Write([]byte{0, 1 + addressSize, 2}) // set address
		binary.Write(b, binary.LittleEndian, r.low)
		b.WriteByte(4) // set file
		uleb(b, r.file)
		b.WriteByte(3) // advance line, from 1
		sleb(b, r.line-1)
		b.WriteByte(1)              // copy
		b.Write([]byte{2, 2})       // advance past the body
		b.Write([]byte{0, 1, 0x01}) // end sequence
	}
	return b.Bytes()
}

func section(b *bytes.Buffer, id byte, body []byte) {
	b.WriteByte(id)
	uleb(b, len(body))
	b.Write(body)
}

func custom(b *bytes.Buffer, name string, body []byte) {
	payload := &bytes.Buffer{}
	str8(payload, name)
	payload.Write(body)
	section(b, 0, payload.Bytes())
}

func counted(n int, body []byte) []byte {
	b := &bytes.Buffer{}
	uleb(b, n)
	b.Write(body)
	return b.Bytes()
}

// sized writes body behind DWARF's four-byte length.
func sized(b *bytes.Buffer, body []byte) {
	binary.Write(b, binary.LittleEndian, uint32(len(body)))
	b.Write(body)
}

// str is DWARF's string and str8 is wasm's.
func str(b *bytes.Buffer, s string) { b.WriteString(s); b.WriteByte(0) }

func str8(b *bytes.Buffer, s string) { uleb(b, len(s)); b.WriteString(s) }

func uleb(b *bytes.Buffer, n int) { b.Write(binary.AppendUvarint(nil, uint64(n))) }

func sleb(b *bytes.Buffer, n int) {
	for {
		c := byte(n & 0x7f)
		n >>= 7
		if n == 0 && c&0x40 == 0 || n == -1 && c&0x40 != 0 {
			b.WriteByte(c)
			return
		}
		b.WriteByte(c | 0x80)
	}
}
