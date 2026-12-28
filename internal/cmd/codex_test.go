package cmd

import (
	"bytes"
	"strings"
	"testing"
)

func TestCodexTrustContract(t *testing.T) {
	root := NewRootCmd()
	leaf, rest, err := root.Find([]string{"codex", "trust"})
	if err != nil || len(rest) != 0 || leaf.CommandPath() != "zensu codex trust" {
		t.Fatalf("locate codex trust: %v %v", rest, err)
	}
	for _, name := range []string{"preview", "diff", "from", "json"} {
		if leaf.Flags().Lookup(name) == nil {
			t.Errorf("missing --%s", name)
		}
	}
	var output bytes.Buffer
	root.SetOut(&output)
	root.SetArgs([]string{"codex", "trust", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"zensu@zensu", "trust once", "preview only", "--from"} {
		if !strings.Contains(output.String(), text) {
			t.Errorf("help missing %q", text)
		}
	}
}

func TestCodexTrustRejectsUnattendedFlagsAndInvalidInput(t *testing.T) {
	for _, arg := range []string{"--yes", "--all", "--force", "--trust", "trust", "--from=../unsafe", "--from=0.13", "--from=1.2.03"} {
		root := NewRootCmd()
		root.SetArgs([]string{"codex", "trust", arg})
		if err := root.Execute(); err == nil || !strings.Contains(err.Error(), strings.Split(arg, "=")[0]) {
			t.Errorf("%q: unexpected result %v", arg, err)
		}
	}
}
