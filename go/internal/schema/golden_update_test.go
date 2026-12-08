package schema

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"unicode/utf16"
)

// updateGoldenFiles adds a hash entry for every migration missing from the
// golden file. Existing entries are never rewritten. Run it with
// go test ./internal/schema/ -run TestGooseFilesMatchPython -args -update-golden
func updateGoldenFiles(goldenPath, dir string) error {
	raw, err := os.ReadFile(goldenPath)
	if err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return err
	}
	files, ok := doc["files"].(map[string]any)
	if !ok {
		return errors.New("golden has no files object")
	}
	paths, err := filepath.Glob(filepath.Join(dir, "*.sql"))
	if err != nil {
		return err
	}
	for _, path := range paths {
		name := filepath.Base(path)
		if _, ok := files[name]; ok {
			continue
		}
		text, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		statements, err := UpStatements(string(text))
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		hashes := make([]any, 0, len(statements))
		for _, s := range statements {
			sum := sha256.Sum256([]byte(s))
			hashes = append(hashes, hex.EncodeToString(sum[:]))
		}
		files[name] = map[string]any{"ok": hashes}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", " ")
	if err := enc.Encode(doc); err != nil {
		return err
	}
	info, err := os.Stat(goldenPath)
	if err != nil {
		return err
	}
	return os.WriteFile(goldenPath, asciiJSON(buf.Bytes()), info.Mode().Perm())
}

// asciiJSON escapes non-ASCII and DEL the way Python's json.dumps does, so the
// regenerated file diffs cleanly against the Python-written original.
func asciiJSON(in []byte) []byte {
	var out bytes.Buffer
	for _, r := range string(in) {
		switch {
		case r < 0x7f:
			out.WriteRune(r)
		case r > 0xffff:
			r1, r2 := utf16.EncodeRune(r)
			fmt.Fprintf(&out, "\\u%04x\\u%04x", r1, r2)
		default:
			fmt.Fprintf(&out, "\\u%04x", r)
		}
	}
	return out.Bytes()
}
