package codextrust

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/pmezard/go-difflib/difflib"
)

type change struct {
	Path   string `json:"path"`
	Status string `json:"status"`
}

func changesBetween(oldFiles, newFiles map[string][]byte) []change {
	changes := []change{}
	for path, old := range oldFiles {
		if next, ok := newFiles[path]; !ok {
			changes = append(changes, change{path, "removed"})
		} else if !bytes.Equal(old, next) {
			changes = append(changes, change{path, "modified"})
		}
	}
	for path := range newFiles {
		if _, ok := oldFiles[path]; !ok {
			changes = append(changes, change{path, "added"})
		}
	}
	slices.SortFunc(changes, func(a, b change) int { return strings.Compare(a.Path, b.Path) })
	return changes
}

// Escape control sequences and invisible direction changes in untrusted text.
func safe(s string) string {
	var out strings.Builder
	out.Grow(len(s))
	for _, r := range s {
		if r == '\t' || r == '\n' || (unicode.IsPrint(r) && !unicode.In(r, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector)) {
			out.WriteRune(r)
		} else {
			fmt.Fprintf(&out, "\\u{%x}", r)
		}
	}
	return out.String()
}

// Keep the final line terminator significant when comparing two releases.
func patchLines(data []byte) []string {
	var lines []string
	for line := range strings.Lines(string(data)) {
		if !strings.HasSuffix(line, "\n") {
			line += "\n\\ No newline at end of file\n"
		}
		lines = append(lines, line)
	}
	return lines
}

func writePatch(w io.Writer, c change, before, after []byte) error {
	path := strings.NewReplacer("\n", "\\n", "\t", "\\t").Replace(safe(c.Path))
	from, to := "a/"+path, "b/"+path
	if c.Status == "added" {
		from = "/dev/null"
	} else if c.Status == "removed" {
		to = "/dev/null"
	}
	if _, err := fmt.Fprintf(w, "--- %s\n+++ %s\n", from, to); err != nil {
		return err
	}
	if len(before)+len(after) == 0 {
		_, err := io.WriteString(w, "(empty file)\n")
		return err
	}

	// Bound the line matcher's worst-case cost as well as the bytes it copies.
	for _, data := range [][]byte{before, after} {
		reason := ""
		switch {
		case len(data) > 512<<10 || bytes.Count(data, []byte("\n")) > 4096:
			reason = "Large file"
		case bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data):
			reason = "Binary file"
		default:
			continue
		}
		summary := func(data []byte, absent bool) string {
			if absent {
				return "absent"
			}
			return fmt.Sprintf("%d bytes, SHA-256 %x", len(data), sha256.Sum256(data))
		}
		_, err := fmt.Fprintf(w, "%s (text patch omitted)\n- %s\n+ %s\n", reason,
			summary(before, c.Status == "added"), summary(after, c.Status == "removed"))
		return err
	}

	patch, err := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{
		A: patchLines(before), B: patchLines(after), Context: 3,
	})
	if err != nil {
		return err
	}
	_, err = io.WriteString(w, safe(patch))
	return err
}
