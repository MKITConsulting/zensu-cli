package codextrust

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestChangesBetween(t *testing.T) {
	old := map[string][]byte{"z": {}, "same": []byte("a"), "a": []byte("x")}
	next := map[string][]byte{"m": {}, "same": []byte("a"), "a": []byte("y")}
	want := []change{{"a", "modified"}, {"m", "added"}, {"z", "removed"}}
	if got := changesBetween(old, next); !reflect.DeepEqual(got, want) {
		t.Fatalf("changes = %v, want %v", got, want)
	}
}

func TestReviewPatches(t *testing.T) {
	for _, tc := range []struct {
		status, old, next string
		contains          []string
	}{
		{"modified", "context\nbefore\n", "context\nafter\n", []string{"--- a/start.sh", "+++ b/start.sh", " context\n-before\n+after\n"}},
		{"modified", "last", "last\n", []string{"-last\n\\ No newline at end of file\n+last\n"}},
		{"added", "", "first\n", []string{"--- /dev/null", "+++ b/start.sh", "+first\n"}},
		{"removed", "old\n", "", []string{"--- a/start.sh", "+++ /dev/null", "-old\n"}},
		{"added", "", "", []string{"+++ b/start.sh", "empty file"}},
		{"removed", "", "", []string{"--- a/start.sh", "empty file"}},
	} {
		var b bytes.Buffer
		if err := writePatch(&b, change{"start.sh", tc.status}, []byte(tc.old), []byte(tc.next)); err != nil {
			t.Fatal(err)
		}
		for _, part := range tc.contains {
			if !strings.Contains(b.String(), part) {
				t.Errorf("%s patch missing %q in %q", tc.status, part, b.String())
			}
		}
	}
}

func TestReviewEscapesTerminalSequences(t *testing.T) {
	if got := safe("Grüße\t\n\r\x1b[2J\u009b\u202e\u200b\ufe0f"); got != "Grüße\t\n\\u{d}\\u{1b}[2J\\u{9b}\\u{202e}\\u{200b}\\u{fe0f}" {
		t.Fatalf("unsafe output %q", got)
	}
	var b bytes.Buffer
	if err := writePatch(&b, change{"a\nforged\x1b", "added"}, nil, []byte("ok\r\x1b[2J\n")); err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(b.String(), "\r\x1b") || strings.Contains(b.String(), "\nforged") {
		t.Fatalf("unsafe patch %q", b.String())
	}
}

func TestReviewSummarizesBinaryAndLargePatches(t *testing.T) {
	old := []byte("before")
	for _, next := range [][]byte{{0, 'a'}, {0xff}, bytes.Repeat([]byte("x"), 1<<20), bytes.Repeat([]byte("\n"), 100_000)} {
		var b bytes.Buffer
		if err := writePatch(&b, change{"script", "modified"}, old, next); err != nil {
			t.Fatal(err)
		}
		for _, data := range [][]byte{old, next} {
			if b.Len() > 500 || !strings.Contains(b.String(), fmt.Sprintf("%x", sha256.Sum256(data))) {
				t.Fatalf("missing digest or unbounded output (%d bytes)", b.Len())
			}
		}
	}
}

type failedReviewWriter struct{}

func (failedReviewWriter) Write([]byte) (int, error) { return 0, errors.New("write failed") }

func TestPatchWriteFailurePropagates(t *testing.T) {
	if err := writePatch(failedReviewWriter{}, change{"start.sh", "added"}, nil, []byte("new\n")); err == nil {
		t.Fatal("ignored review output failure")
	}
}
