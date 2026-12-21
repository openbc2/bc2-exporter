package main

import "bc2export/internal/d3d9asm"

// newDisassembler gives the D3D9 shader disassembler: pure Go (internal/d3d9asm) on every OS, its text byte-identical to
// D3DDisassemble of D3DCompiler_47.dll with flags 0 minus the blob's trailing NUL (every caller trims it). The returned
// function gives the text, or an error text when the bytecode cannot be read. The DLL is only the oracle of
// shaderdump_oracle_windows_test.go.
func newDisassembler() (func(code []byte) (string, string), error) {
	return func(code []byte) (string, string) {
		text, err := d3d9asm.Disassemble(code)
		if err != nil {
			return "", err.Error()
		}
		return text, ""
	}, nil
}
