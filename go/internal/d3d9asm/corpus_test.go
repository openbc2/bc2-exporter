package d3d9asm

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// The corpus test compares Disassemble with the D3DCompiler_47 text stored
// next to each bytecode in a shader dump (shader-dump output): shaders/*.bin
// is the exact input, the part of shaders/*.txt after the
// "---- disassembly ----" line is the DLL text (CRLF written by the dump, the
// NUL trimmed, one "\n" added by the dump writer). The whole text is
// compared. Set BC2_SHADER_DUMP to the dump folder (the one holding
// index.txt); the test is skipped when it is unset.

const disassemblyMarker = "---- disassembly ----\n"

// expectedText reads the DLL text of one dump .txt file.
func expectedText(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	at := strings.Index(text, disassemblyMarker)
	if at < 0 {
		return "", fmt.Errorf("%s: no %q line", path, disassemblyMarker)
	}
	text = text[at+len(disassemblyMarker):]
	if !strings.HasSuffix(text, "\n\n") {
		return "", fmt.Errorf("%s: the disassembly does not end in a blank line", path)
	}
	return strings.TrimSuffix(text, "\n"), nil
}

var digitsRun = regexp.MustCompile(`[0-9]+`)

// diffClass names a mismatch by the mnemonic of the expected line with the
// digits replaced, so equal causes group together.
func diffClass(want string) string {
	fields := strings.Fields(want)
	if len(fields) == 0 {
		return "(missing line)"
	}
	return digitsRun.ReplaceAllString(fields[0], "N")
}

type diffBucket struct {
	count   int
	example string
}

func TestCorpus(t *testing.T) {
	dump := os.Getenv("BC2_SHADER_DUMP")
	if dump == "" {
		t.Skip("BC2_SHADER_DUMP is not set (folder of a shader dump)")
	}
	bins, err := filepath.Glob(filepath.Join(dump, "shaders", "*.bin"))
	if err != nil || len(bins) == 0 {
		t.Skip("no shaders/*.bin in " + dump)
	}
	sort.Strings(bins)
	buckets := map[string]*diffBucket{}
	equal := 0
	bytes := 0
	for _, bin := range bins {
		name := filepath.Base(bin)
		wantText, err := expectedText(strings.TrimSuffix(bin, ".bin") + ".txt")
		if err != nil {
			t.Fatal(err)
		}
		bytes += len(wantText)
		code, err := os.ReadFile(bin)
		if err != nil {
			t.Fatal(err)
		}
		gotText, err := Disassemble(code)
		if err != nil {
			gotText = "error: " + err.Error()
		}
		if gotText == wantText {
			equal++
			continue
		}
		class, example, _ := firstDiff(name, strings.Split(wantText, "\n"), strings.Split(gotText, "\n"))
		bucket := buckets[class]
		if bucket == nil {
			bucket = &diffBucket{example: example}
			buckets[class] = bucket
		}
		bucket.count++
	}
	t.Logf("whole text equal on %d of %d shaders (%d expected bytes)", equal, len(bins), bytes)
	if len(buckets) == 0 {
		return
	}
	var classes []string
	for class := range buckets {
		classes = append(classes, class)
	}
	sort.Strings(classes)
	for _, class := range classes {
		t.Errorf("diff class %s: %d shaders, e.g. %s", class, buckets[class].count, buckets[class].example)
	}
}

// firstDiff finds the first differing line and returns its class and a
// one-line example.
func firstDiff(name string, want, got []string) (string, string, bool) {
	for i := 0; i < len(want) || i < len(got); i++ {
		wantLine := "(none)"
		gotLine := "(none)"
		if i < len(want) {
			wantLine = want[i]
		}
		if i < len(got) {
			gotLine = got[i]
		}
		if wantLine == gotLine {
			continue
		}
		example := fmt.Sprintf("%s line %d: want %q got %q", name, i, wantLine, gotLine)
		if strings.HasPrefix(gotLine, "error: ") {
			return "error", example, false
		}
		return diffClass(wantLine), example, false
	}
	return "", "", true
}
