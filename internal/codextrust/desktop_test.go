package codextrust

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func setupDesktop(t *testing.T) *fixture {
	t.Helper()
	f := setupReview(t)
	// Desktop also selects disabled hooks marked as modified. Model the
	// ordinary case first: the disabled and managed hooks need no approval.
	f.hooks[3].TrustStatus = "trusted"
	f.hooks[4].TrustStatus = "managed"
	detail := make([]map[string]string, 0)
	for _, h := range f.hooks {
		if h.PluginID == pluginID {
			detail = append(detail, map[string]string{"key": h.Key, "eventName": h.EventName})
		}
	}
	f.detail = map[string]any{
		"marketplaceName": "zensu", "marketplacePath": f.marketPath, "hooks": detail,
		"summary": marketEntry(f.marketPath)["plugins"].([]map[string]any)[0],
	}
	f.saveConfig(t)
	return f
}

func (f *fixture) saveConfig(t *testing.T) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.home, "config.toml"), []byte(f.revision), 0600); err != nil {
		t.Fatal(err)
	}
}

// Simulate only the external Desktop write. The CLI must never write in this flow.
func (f *fixture) desktopClick(t *testing.T) {
	t.Helper()
	for i := range f.hooks {
		h := &f.hooks[i]
		if h.PluginID == pluginID && h.pending() {
			h.TrustStatus = "trusted"
			decl, content, _ := strings.Cut(h.CurrentHash, "/")
			f.state[h.Key] = map[string]any{"trusted_hash": decl, "trusted_content_hash": content}
		}
	}
	f.revision = "desktop-approved"
	f.saveConfig(t)
}

func TestDesktopReviewBeforeNativeClick(t *testing.T) {
	f := setupDesktop(t)
	launches := 0
	err := f.run("trust\n", Options{Diff: true, OpenURL: func(link string) error {
		launches++
		if link != f.wantLink() || f.opens != f.closes || f.writes != 0 || f.hooks[0].TrustStatus != "modified" {
			t.Fatalf("premature approval or invalid link %q", link)
		}
		for _, want := range []string{"2 changed files", "+echo new", "2 of 5", "Trust all", "zensu@zensu", "outside the sandbox"} {
			if !strings.Contains(f.output.String(), want) {
				t.Errorf("missing %q before launch", want)
			}
		}
		f.desktopClick(t)
		return nil
	}})
	if err != nil || launches != 1 || f.writes != 0 || f.opens != f.closes || f.hooks[5].TrustStatus != "modified" {
		t.Fatalf("launches=%d writes=%d err=%v", launches, f.writes, err)
	}
	out := f.output.String()
	if !strings.Contains(out, "Verified 2") || strings.Contains(out, "Type trust") || strings.Contains(out, "zensu@other") {
		t.Fatal(out)
	}
}

func TestDesktopFailsClosed(t *testing.T) {
	for name, change := range map[string]func(*fixture){
		"disabled pending":  func(f *fixture) { f.hooks[3].TrustStatus = "modified" },
		"managed pending":   func(f *fixture) { f.hooks[4].TrustStatus = "untrusted" },
		"unavailable":       func(f *fixture) { f.detail = nil },
		"wrong plugin":      func(f *fixture) { f.detail["summary"].(map[string]any)["id"] = "zensu@other" },
		"other version":     func(f *fixture) { f.detail["summary"].(map[string]any)["localVersion"] = "1.0.0" },
		"other marketplace": func(f *fixture) { f.detail["marketplacePath"] = "other" },
		"missing key":       func(f *fixture) { f.detail["hooks"] = f.detail["hooks"].([]map[string]string)[1:] },
		"duplicate key":     func(f *fixture) { hooks := f.detail["hooks"].([]map[string]string); hooks[0] = hooks[1] },
		"other event":       func(f *fixture) { f.detail["hooks"].([]map[string]string)[0]["eventName"] = "stop" },
		"changed selection": func(f *fixture) { f.beforeCheck = func() { f.hooks[0].TrustStatus = "trusted" } },
		"changed files":     func(f *fixture) { f.beforeCheck = func() { f.files["README.md"] = nil } },
	} {
		t.Run(name, func(t *testing.T) {
			f := setupDesktop(t)
			change(f)
			err := f.run("trust\n", Options{OpenURL: func(string) error { t.Fatal("unexpected launch"); return nil }})
			if err == nil || f.writes != 0 || strings.Contains(f.output.String(), "codex://") || strings.Contains(err.Error(), "private") {
				t.Fatalf("unsafe handoff %v: %s", err, f.output.String())
			}
		})
	}
}

func TestDesktopIgnoresUnrelatedSaveAndTimesOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setupDesktop(t)
		start := time.Now()
		err := f.run("trust\n", Options{OpenURL: func(string) error {
			f.revision = "another-project-saved"
			f.saveConfig(t)
			return nil
		}})
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != 2*time.Minute ||
			f.opens != 3 || f.writes != 0 || strings.Contains(f.output.String(), "Verified ") {
			t.Fatalf("unexpected result %v after %v, reads=%d writes=%d", err, time.Since(start), f.opens, f.writes)
		}
	})
}

func TestDesktopHandoffIsNotApproval(t *testing.T) {
	for _, mode := range []string{"cancelled", "launch failed", "partial", "missing hashes", "changed installation", "changed hash"} {
		t.Run(mode, func(t *testing.T) {
			f := setupDesktop(t)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			opened := false
			err := f.review(ctx, Options{OpenURL: func(string) error {
				opened = true
				switch mode {
				case "launch failed":
					return errors.New("private launch error")
				case "cancelled":
					cancel()
				default:
					f.desktopClick(t)
					switch mode {
					case "partial":
						f.hooks[1].TrustStatus = "modified"
					case "missing hashes":
						delete(f.state, f.hooks[1].Key)
					case "changed installation":
						f.files["README.md"] = nil
					case "changed hash":
						f.hooks[0].CurrentHash = f.hooks[1].CurrentHash
					}
				}
				return nil
			}}, strings.NewReader("trust\n"), &f.output)
			if err == nil || !opened || f.writes != 0 || strings.Contains(f.output.String(), "Verified ") || strings.Contains(err.Error(), "private") {
				t.Fatalf("unsafe result %v: %s", err, f.output.String())
			}
		})
	}
}
