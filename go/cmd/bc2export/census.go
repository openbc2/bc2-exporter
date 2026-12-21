package main

import (
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
)

func init() { registerPort("census", runCensus) }

type censusDocument struct {
	GamePath string            `json:"game_path"`
	Tree     []censusPartition `json:"tree"`
}

type censusPartition struct {
	Tag      string           `json:"tag"`
	Children []censusInstance `json:"children"`
}

type censusInstance struct {
	Tag   string `json:"tag"`
	Attrs struct {
		Type string `json:"type"`
	} `json:"attrs"`
	Children []struct {
		Attrs struct {
			Name string `json:"name"`
		} `json:"attrs"`
	} `json:"children"`
}

type censusDir struct {
	Instances  int `json:"instances"`
	Partitions int `json:"partitions"`
}

type censusClass struct {
	Type           string               `json:"type"`
	Instances      int                  `json:"instances"`
	Partitions     int                  `json:"partitions"`
	PartitionPaths []string             `json:"partition_paths"`
	TopLevelDirs   map[string]censusDir `json:"top_level_dirs"`
	Examples       []string             `json:"examples"`
	Fields         map[string]int       `json:"fields"`
	Exporter       []string             `json:"exporter"`
	Rust           []string             `json:"rust"`
	DroppedFields  []string             `json:"dropped_fields,omitempty"`
}

type censusSummary struct {
	Classes   int `json:"classes"`
	Exported  int `json:"exported"`
	RustRead  int `json:"rust_read"`
	Instances int `json:"instances"`
}

type censusReport struct {
	Summary censusSummary  `json:"summary"`
	Classes []*censusClass `json:"classes"`
}

func censusGameKey(gamePath string) string {
	return strings.ToLower(strings.ReplaceAll(gamePath, "\\", "/"))
}

// The catalogue indexes archive records. Only records with a DBX output
// belong in the inventory, and the game path joins those records to the JSON.
func censusInventory(path string) (map[string]bool, error) {
	var catalogue struct {
		Columns []string            `json:"columns"`
		Records [][]json.RawMessage `json:"records"`
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &catalogue); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	pathColumn := slices.Index(catalogue.Columns, "path")
	dbxColumn := slices.Index(catalogue.Columns, "dbx")
	if pathColumn < 0 || dbxColumn < 0 {
		return nil, fmt.Errorf("%s: missing path or dbx column", path)
	}
	inventory := make(map[string]bool)
	for i, record := range catalogue.Records {
		var gamePath, dbxPath string
		if len(record) <= max(pathColumn, dbxColumn) ||
			json.Unmarshal(record[dbxColumn], &dbxPath) != nil ||
			json.Unmarshal(record[pathColumn], &gamePath) != nil || gamePath == "" {
			return nil, fmt.Errorf("%s: invalid record %d", path, i+1)
		}
		if dbxPath != "" {
			inventory[censusGameKey(gamePath)] = false
		}
	}
	return inventory, nil
}

func censusCount(root string, inventory map[string]bool) ([]*censusClass, error) {
	var paths []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".dbx.json") {
			paths = append(paths, path)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	classes := make(map[string]*censusClass)
	dirs := make(map[string]string)
	// Overlap file reads in bounded batches and count in walk order for
	// deterministic example paths and errors.
	const workers = 8
	for batch := range slices.Chunk(paths, 128) {
		docs := make([]censusDocument, len(batch))
		errs := make([]error, len(batch))
		var wg sync.WaitGroup
		for worker := range min(workers, len(batch)) {
			wg.Go(func() {
				for i := worker; i < len(batch); i += workers {
					docs[i], errs[i] = censusReadDocument(batch[i])
				}
			})
		}
		wg.Wait()
		for i, doc := range docs {
			if errs[i] != nil {
				return nil, errs[i]
			}
			key := censusGameKey(doc.GamePath)
			seen, listed := inventory[key]
			if !listed || seen {
				return nil, fmt.Errorf("%s: unexpected or duplicate DBX game path %q", batch[i], doc.GamePath)
			}
			inventory[key] = true
			censusCountDocument(classes, dirs, doc)
		}
	}
	for _, path := range slices.Sorted(maps.Keys(inventory)) {
		if !inventory[path] {
			return nil, fmt.Errorf("missing DBX JSON for catalogue path %q", path)
		}
	}
	rows := slices.Collect(maps.Values(classes))
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Instances != rows[j].Instances {
			return rows[i].Instances > rows[j].Instances
		}
		return rows[i].Type < rows[j].Type
	})
	return rows, nil
}

func censusReadDocument(path string) (censusDocument, error) {
	var doc censusDocument
	data, err := os.ReadFile(path)
	if err != nil {
		return doc, err
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return doc, fmt.Errorf("%s: %w", path, err)
	}
	return doc, nil
}

func censusCountDocument(classes map[string]*censusClass, dirs map[string]string, doc censusDocument) {
	gamePath := strings.ReplaceAll(doc.GamePath, "\\", "/")
	dir := "(root)"
	if first, _, found := strings.Cut(gamePath, "/"); found {
		key := strings.ToLower(first)
		dir = dirs[key]
		if dir == "" {
			dir = first + "/"
			dirs[key] = dir
		}
	}
	for _, partition := range doc.Tree {
		if partition.Tag != "partition" {
			continue
		}
		partitionTypes := make(map[string]bool)
		for _, instance := range partition.Children {
			className := instance.Attrs.Type
			if instance.Tag != "instance" || className == "" {
				continue
			}
			row := classes[className]
			if row == nil {
				row = &censusClass{
					Type:         className,
					TopLevelDirs: make(map[string]censusDir),
					Fields:       make(map[string]int),
				}
				classes[className] = row
			}
			row.Instances++
			split := row.TopLevelDirs[dir]
			split.Instances++
			if !partitionTypes[className] {
				partitionTypes[className] = true
				row.Partitions++
				split.Partitions++
				row.PartitionPaths = append(row.PartitionPaths, doc.GamePath)
				if len(row.Examples) < 3 && !slices.Contains(row.Examples, doc.GamePath) {
					row.Examples = append(row.Examples, doc.GamePath)
				}
			}
			row.TopLevelDirs[dir] = split
			fields := make(map[string]bool)
			for _, child := range instance.Children {
				name := child.Attrs.Name
				if name != "" && !fields[name] {
					fields[name] = true
					row.Fields[name]++
				}
			}
		}
	}
}

type censusSource struct {
	path, text string
}

// exporterSource is the Go source of this exe: census and gaps match the game's classes against the code that reads them, and the exe
// must do that where it is run, not only on the machine it was built on (a source path baked in at build time is not there).
//
//go:embed *.go
var exporterSource embed.FS

func censusReadSources(root string, extensions ...string) ([]censusSource, error) {
	return censusReadFS(os.DirFS(root), extensions...)
}

// censusExporterSources reads the exporter's own source (exporterSource), the same files and names as the folder listing.
func censusExporterSources() ([]censusSource, error) {
	return censusReadFS(exporterSource, ".go")
}

func censusReadFS(fsys fs.FS, extensions ...string) ([]censusSource, error) {
	var sources []censusSource
	err := fs.WalkDir(fsys, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !slices.Contains(extensions, filepath.Ext(entry.Name())) {
			return nil
		}
		data, err := fs.ReadFile(fsys, path)
		if err != nil {
			return err
		}
		sources = append(sources, censusSource{path, string(data)})
		return nil
	})
	return sources, err
}

func censusMentions(sources []censusSource, name string) []string {
	files := []string{}
	for _, source := range sources {
		if strings.Contains(source.text, name) {
			files = append(files, source.path)
		}
	}
	return files
}

func censusMatch(rows []*censusClass, exporter, rust []censusSource) censusReport {
	report := censusReport{Summary: censusSummary{Classes: len(rows)}, Classes: rows}
	fieldMentioned := make(map[string]bool)
	for _, row := range rows {
		shortName := row.Type[strings.LastIndexByte(row.Type, '.')+1:]
		row.Exporter = censusMentions(exporter, shortName)
		row.Rust = censusMentions(rust, shortName)
		report.Summary.Instances += row.Instances
		if len(row.Rust) > 0 {
			report.Summary.RustRead++
		}
		if len(row.Exporter) == 0 {
			continue
		}
		report.Summary.Exported++
		for _, name := range slices.Sorted(maps.Keys(row.Fields)) {
			mentioned, checked := fieldMentioned[name]
			if !checked {
				for _, source := range exporter {
					if strings.Contains(source.text, name) {
						mentioned = true
						break
					}
				}
				fieldMentioned[name] = mentioned
			}
			if !mentioned {
				row.DroppedFields = append(row.DroppedFields, name)
			}
		}
	}
	return report
}

func censusMarkdown(report censusReport) []byte {
	var b strings.Builder
	summary := report.Summary
	fmt.Fprintf(&b, "# Arica DBX class census\n\nClasses %d, exported %d, Rust-read %d, instances %d.\n\n",
		summary.Classes, summary.Exported, summary.RustRead, summary.Instances)
	b.WriteString("Exporter and Rust columns use a case-sensitive substring name-match heuristic on the short class name. ")
	b.WriteString("Paths are relative to `go/cmd/bc2export` and `crates`, respectively. ")
	b.WriteString("Directory counts are instances / partitions and group directory names case-insensitively. ")
	b.WriteString("Field counts count each instance once per depth-1 name. ")
	b.WriteString("All partition game paths are listed in [census.json](census.json).\n\n")
	b.WriteString("| Class | Instances | Partitions | Top-level directories | Example game paths | Fields (instances) | Exporter | Rust |\n")
	b.WriteString("| --- | ---: | ---: | --- | --- | --- | --- | --- |\n")
	for _, row := range report.Classes {
		var dirs, fields []string
		for _, name := range slices.Sorted(maps.Keys(row.TopLevelDirs)) {
			split := row.TopLevelDirs[name]
			dirs = append(dirs, fmt.Sprintf("%s (%d / %d)", name, split.Instances, split.Partitions))
		}
		for _, name := range slices.Sorted(maps.Keys(row.Fields)) {
			fields = append(fields, fmt.Sprintf("%s (%d)", name, row.Fields[name]))
		}
		fmt.Fprintf(&b, "| %s | %d | %d | %s | %s | %s | %s | %s |\n",
			censusCell([]string{row.Type}), row.Instances, row.Partitions, censusCell(dirs), censusCell(row.Examples),
			censusCell(fields), censusCell(row.Exporter), censusCell(row.Rust))
	}
	b.WriteString("\n## Dropped fields of exported classes\n\n")
	b.WriteString("A depth-1 field is listed when its name has no case-sensitive substring match in the exporter Go sources.\n\n")
	b.WriteString("| Class | Dropped fields |\n| --- | --- |\n")
	for _, row := range report.Classes {
		if len(row.Exporter) > 0 {
			fmt.Fprintf(&b, "| %s | %s |\n", censusCell([]string{row.Type}), censusCell(row.DroppedFields))
		}
	}
	return []byte(b.String())
}

func censusCell(values []string) string {
	return strings.ReplaceAll(strings.Join(values, ", "), "|", "\\|")
}

func runCensus(args []string) error {
	flags := flag.NewFlagSet("census", flag.ExitOnError)
	out := flags.String("out", "out-census", "output folder (receives census.json and census.md)")
	feMap := flags.String("fe", "", "converted map folder holding catalogue.json and dbx/ (e.g. <BC2_DATA>/fe/arica)")
	rustCrates := flags.String("rust", "", "OpenBC2 crates folder for the Rust column")
	flags.Parse(args)
	if flags.NArg() != 0 {
		return fmt.Errorf("census: unexpected argument %q", flags.Arg(0))
	}
	if *feMap == "" || *rustCrates == "" {
		return fmt.Errorf("census: need --fe <converted map dir> and --rust <OpenBC2/crates>")
	}
	censusArica := *feMap
	censusRust := *rustCrates
	outPath, err := filepath.Abs(*out)
	if err != nil {
		return err
	}
	inventory, err := censusInventory(filepath.Join(censusArica, "catalogue.json"))
	if err != nil {
		return err
	}
	rows, err := censusCount(filepath.Join(censusArica, "dbx"), inventory)
	if err != nil {
		return err
	}
	exporter, err := censusExporterSources()
	if err != nil {
		return err
	}
	rust, err := censusReadSources(censusRust, ".rs", ".mjs")
	if err != nil {
		return err
	}
	report := censusMatch(rows, exporter, rust)
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	wr := writer{root: outPath, dirs: make(map[string]bool)}
	if err := wr.write("census.json", append(data, '\n')); err != nil {
		return err
	}
	if err := wr.write("census.md", censusMarkdown(report)); err != nil {
		return err
	}
	fmt.Println(outPath)
	return nil
}
