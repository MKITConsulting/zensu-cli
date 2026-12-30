package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCodexTrustContract(t *testing.T) {
	root := NewRootCmd()
	leaf, rest, err := root.Find([]string{"codex", "trust"})
	if err != nil || len(rest) != 0 || leaf.CommandPath() != "zensu codex trust" {
		t.Fatalf("locate codex trust: %v %v", rest, err)
	}
	for _, name := range []string{"preview", "diff", "from", "json", "no-open", "terminal"} {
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
	for _, text := range []string{"zensu@zensu", "Trust all", "--terminal", "trust once", "preview only", "--from", "loaded chats", "--no-open"} {
		if !strings.Contains(output.String(), text) {
			t.Errorf("help missing %q", text)
		}
	}
}

func TestCodexTrustRejectsConflictingModes(t *testing.T) {
	root := NewRootCmd()
	root.SetArgs([]string{"codex", "trust", "--terminal", "--no-open"})
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "terminal") || !strings.Contains(err.Error(), "no-open") {
		t.Fatalf("expected conflicting mode error, got %v", err)
	}
}

func TestCodexDesktopOpener(t *testing.T) {
	remote := []string{"SSH_CONNECTION", "SSH_CLIENT", "SSH_TTY"}
	for _, key := range remote {
		t.Setenv(key, "")
	}
	t.Setenv("DISPLAY", ":1")
	if desktopOpener(false) == nil || desktopOpener(true) != nil {
		t.Fatal("local launch should respect --no-open")
	}
	for _, key := range remote {
		t.Setenv(key, "remote")
		if desktopOpener(false) != nil {
			t.Errorf("%s should suppress Desktop launch", key)
		}
		t.Setenv(key, "")
	}
	if runtime.GOOS == "linux" {
		t.Setenv("DISPLAY", "")
		t.Setenv("WAYLAND_DISPLAY", "")
		if desktopOpener(false) != nil {
			t.Fatal("headless Linux should suppress Desktop launch")
		}
	}
}

func TestCodexDesktopOpenerWaitsForMacOS(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS URL handler")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("SSH_CONNECTION", "")
	t.Setenv("SSH_CLIENT", "")
	t.Setenv("SSH_TTY", "")
	t.Setenv("LINK_RECORD", filepath.Join(dir, "record"))
	launcher := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$LINK_RECORD\"\nexit 7\n"
	if err := os.WriteFile(filepath.Join(dir, "open"), []byte(launcher), 0700); err != nil {
		t.Fatal(err)
	}
	link := "codex://plugins/zensu?marketplacePath=%2Fcustom+%26+test%2Fmarketplace.json"
	if err := desktopOpener(false)(link); err == nil {
		t.Fatal("expected macOS launch failure to reach the manual fallback")
	}
	got, err := os.ReadFile(os.Getenv("LINK_RECORD"))
	if err != nil || string(got) != link+"\n" {
		t.Fatalf("unexpected launcher arguments %q, %v", got, err)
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
