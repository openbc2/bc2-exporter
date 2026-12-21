//go:build windows

package main

import (
	"crypto/sha1"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"testing"
	"unsafe"

	"bc2export/internal/d3d9asm"
	"bc2export/internal/fbrb"
	"bc2export/internal/shaderdb"
)

// The D3D oracle: D3DDisassemble of D3DCompiler_47.dll (flags 0) against the pure-Go internal/d3d9asm, whole text, over every
// DX9 shader of every level's Dx9_Single.res in the game folder and the post-process container of startup-00.fbrb. The DLL
// blob is the text plus one NUL byte. Set BC2_GAME to the game folder; the test is skipped when it is unset or holds no
// Dist/win32. Slow (all levels): run once per wave. It also counts the rare token forms it saw (opcodes, registers,
// modifiers, CTAB types) so the forms never met can be listed.

const d3dCompilerDLL = `C:\Windows\System32\D3DCompiler_47.dll`

// dllDisassembler loads D3DDisassemble (no cgo); the returned function gives the blob bytes or an error text.
func dllDisassembler() (func(code []byte) (string, string), error) {
	dll := syscall.NewLazyDLL(d3dCompilerDLL)
	proc := dll.NewProc("D3DDisassemble")
	if err := proc.Find(); err != nil {
		return nil, fmt.Errorf("no disassembler available: %v", err)
	}
	return func(code []byte) (string, string) {
		var blob uintptr
		hr, _, _ := proc.Call(uintptr(unsafe.Pointer(&code[0])), uintptr(len(code)), 0, 0, uintptr(unsafe.Pointer(&blob)))
		if int32(hr) < 0 || blob == 0 {
			return "", fmt.Sprintf("HRESULT 0x%08x", uint32(hr))
		}
		// ID3DBlob: vtable[2] Release, [3] GetBufferPointer, [4] GetBufferSize
		obj := *(*unsafe.Pointer)(unsafe.Pointer(&blob))
		vtbl := *(*unsafe.Pointer)(obj)
		slot := func(i int) uintptr { return *(*uintptr)(unsafe.Add(vtbl, i*int(unsafe.Sizeof(uintptr(0))))) }
		ptr, _, _ := syscall.SyscallN(slot(3), blob)
		size, _, _ := syscall.SyscallN(slot(4), blob)
		text := make([]byte, size)
		copy(text, unsafe.Slice((*byte)(*(*unsafe.Pointer)(unsafe.Pointer(&ptr))), size))
		syscall.SyscallN(slot(2), blob)
		return string(text), ""
	}, nil
}

// oracleSource is one group of shaders: a level database or the post container.
type oracleSource struct {
	name  string
	codes [][]byte
}

// oracleLevels reads every Levels/<level>/Shaders/Dx9_Single.res (names compared without case, like the store) of the level
// archives (Dist/win32/levels/*/*.fbrb) and the patch archives (Dist/win32/*.fbrb).
func oracleLevels(t *testing.T, game string) []oracleSource {
	levelArchives, err := filepath.Glob(filepath.Join(game, "Dist", "win32", "levels", "*", "*.fbrb"))
	if err != nil {
		t.Fatal(err)
	}
	patchArchives, err := filepath.Glob(filepath.Join(game, "Dist", "win32", "*.fbrb"))
	if err != nil {
		t.Fatal(err)
	}
	archives := append(levelArchives, patchArchives...)
	sort.Strings(archives)
	var out []oracleSource
	for _, path := range archives {
		archive, err := fbrb.Open(path)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		var entries []*fbrb.Entry
		for i := range archive.Entries {
			e := &archive.Entries[i]
			name := strings.ToLower(strings.TrimSuffix(e.Name, ".res"))
			if e.Live() && strings.HasPrefix(name, "levels/") && strings.HasSuffix(name, "/shaders/dx9_single") {
				entries = append(entries, e)
			}
		}
		if len(entries) == 0 {
			continue
		}
		payload, err := archive.OpenPayload()
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		for _, e := range entries {
			data, err := payload.Read(e)
			if err != nil {
				t.Fatalf("%s %s: %v", path, e.Name, err)
			}
			db, err := shaderdb.Parse(data)
			if err != nil {
				t.Fatalf("%s %s: %v", path, e.Name, err)
			}
			if !db.Dx9 {
				continue
			}
			src := oracleSource{name: filepath.Base(filepath.Dir(path)) + "/" + filepath.Base(path) + " " + e.Name}
			for _, s := range append(append([]shaderdb.Shader(nil), db.Ps...), db.Vs...) {
				src.codes = append(src.codes, append([]byte(nil), s.Code...))
			}
			out = append(out, src)
		}
		payload.Close()
	}
	return out
}

func TestD3DOracle(t *testing.T) {
	game := os.Getenv("BC2_GAME")
	if game == "" {
		t.Skip("BC2_GAME is not set (the Bad Company 2 folder)")
	}
	if _, err := os.Stat(filepath.Join(game, "Dist", "win32")); err != nil {
		t.Skip("no Dist/win32 in " + game)
	}
	dll, err := dllDisassembler()
	if err != nil {
		t.Skip(err)
	}
	sources := oracleLevels(t, game)
	post, err := ppLoadContainer(game)
	if err != nil {
		t.Fatal(err)
	}
	postSource := oracleSource{name: "post container " + ppStartupArc}
	for _, r := range post {
		postSource.codes = append(postSource.codes, r.code)
	}
	sources = append(sources, postSource)

	forms := map[string]int{}
	seen := map[[20]byte]bool{}
	totalEqual, totalUnique, failures := 0, 0, 0
	for _, src := range sources {
		equal, unique := 0, 0
		local := map[[20]byte]bool{}
		for _, code := range src.codes {
			digest := sha1.Sum(code)
			if local[digest] {
				continue
			}
			local[digest] = true
			unique++
			want, dllErr := dll(code)
			got, goErr := d3d9asm.Disassemble(code)
			same := false
			switch {
			case dllErr != "" && goErr != nil:
				same = true
				forms["both disassemblers failed"]++
			case dllErr == "" && goErr == nil:
				same = want == got+"\x00"
			}
			if same {
				equal++
			} else {
				failures++
				if failures <= 8 {
					t.Errorf("%s: %s", src.name, oracleDiff(want, dllErr, got, goErr))
				}
			}
			if !seen[digest] {
				seen[digest] = true
				totalUnique++
				if same {
					totalEqual++
				}
				countForms(forms, code)
			}
		}
		t.Logf("%s: whole text equal on %d of %d unique shaders", src.name, equal, unique)
	}
	t.Logf("all sources: whole text equal on %d of %d unique shaders", totalEqual, totalUnique)
	var keys []string
	for key := range forms {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		t.Logf("form %s: %d", key, forms[key])
	}
}

// oracleDiff names the first differing line of the DLL and Go texts.
func oracleDiff(want, dllErr string, got string, goErr error) string {
	if dllErr != "" {
		return "DLL failed (" + dllErr + "), Go did not"
	}
	if goErr != nil {
		return "Go failed: " + goErr.Error()
	}
	wantLines := strings.Split(strings.TrimSuffix(want, "\x00"), "\n")
	gotLines := strings.Split(got, "\n")
	for i := 0; i < len(wantLines) || i < len(gotLines); i++ {
		w, g := "(none)", "(none)"
		if i < len(wantLines) {
			w = wantLines[i]
		}
		if i < len(gotLines) {
			g = gotLines[i]
		}
		if w != g {
			return fmt.Sprintf("line %d: want %q got %q", i, w, g)
		}
	}
	return "texts differ only in the trailing NUL"
}

// countForms counts the token forms the task 1 list left unverified: every opcode, register type, destination modifier,
// relative address register, predication, def values that are not finite, and the CTAB classes / register sets.
func countForms(forms map[string]int, code []byte) {
	prog, err := d3d9asm.Parse(code)
	if err != nil {
		forms["parse error"]++
		return
	}
	for i := range prog.Instructions {
		inst := &prog.Instructions[i]
		line := strings.Fields(instructionName(inst))
		if len(line) > 0 {
			forms["op "+line[0]]++
		}
		if inst.Predicate != nil {
			forms["predicated"]++
		}
		for _, src := range inst.Sources {
			if modifier := (src.Token >> 24) & 0xF; src.Relative && (modifier == 11 || modifier == 12) {
				forms["relative source with _abs"]++
			}
		}
		operands := append([]d3d9asm.Operand(nil), inst.Sources...)
		if inst.Dest != nil {
			operands = append(operands, *inst.Dest)
			mods := (inst.Dest.Token >> 20) & 0xF
			if mods&4 != 0 {
				forms["dest _centroid"]++
			}
			if inst.Opcode == 31 && mods&2 != 0 {
				forms["dcl _pp"]++
			}
		}
		for _, op := range operands {
			forms[fmt.Sprintf("register type %d", op.Type)]++
			if op.Relative {
				forms[fmt.Sprintf("relative via register type %d", (op.Address>>28)&7|(op.Address>>8)&0x18)]++
				if inst.Dest != nil && op.Token == inst.Dest.Token {
					forms["relative destination"]++
				}
			}
		}
		if inst.Opcode == 81 {
			for _, bits := range inst.Values {
				v := float64(math.Float32frombits(bits))
				if math.IsInf(v, 0) || math.IsNaN(v) {
					forms["def inf / nan"]++
				}
			}
		}
	}
	table := d3d9asm.ParseConstantTable(code)
	for _, c := range table.Constants {
		forms[fmt.Sprintf("ctab register set %d", c.Set)]++
		if c.Type != nil {
			forms[fmt.Sprintf("ctab class %d type %d", c.Type.Class, c.Type.Type)]++
			if c.Type.Elements > 1 {
				forms["ctab array"]++
			}
		}
	}
}

// instructionName is the opcode with its control bits, enough to tell the forms apart (if_lt, texldp, break_ge, ...).
func instructionName(inst *d3d9asm.Instruction) string {
	return fmt.Sprintf("%d/%d", inst.Opcode, inst.Control)
}
