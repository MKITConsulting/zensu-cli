package codextrust

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fixture struct {
	reviewer
	hooks                    []hook
	state                    map[string]map[string]any
	settings                 map[string]any
	files                    map[string][]byte
	revision                 string
	opens, closes, writes    int
	marketLists              int
	marketplaces             []map[string]any
	marketPath               string
	detail                   map[string]any
	beforeCheck, beforeWrite func()
	skipSave                 bool
	output                   bytes.Buffer
}

type fakeServer struct{ f *fixture }

func (s fakeServer) Close() { s.f.closes++ }

func (s fakeServer) Call(method string, params, result any) error {
	f := s.f
	var reply any
	switch method {
	case "config/read":
		reply = map[string]any{"layers": []any{map[string]any{"name": map[string]string{"type": "user", "file": filepath.Join(f.home, "config.toml")}, "version": f.revision, "config": map[string]any{"plugins": map[string]any{pluginID: f.settings}, "hooks": map[string]any{"state": f.state}}}}}
	case "hooks/list":
		reply = map[string]any{"data": []any{map[string]any{"cwd": f.cwd, "hooks": f.hooks, "errors": []any{}}}}
	case "plugin/list":
		f.marketLists++
		var query struct{ Cwds, MarketplaceKinds []string }
		b, _ := json.Marshal(params)
		if json.Unmarshal(b, &query) != nil || len(query.Cwds) != 1 || query.Cwds[0] != f.cwd ||
			len(query.MarketplaceKinds) != 1 || query.MarketplaceKinds[0] != "local" {
			return errors.New("expected local marketplaces in the current workspace")
		}
		if f.marketplaces == nil {
			return errors.New("private discovery error")
		}
		reply = map[string]any{"marketplaces": f.marketplaces}
	case "plugin/read":
		b, _ := json.Marshal(params)
		var query struct{ MarketplacePath, PluginName string }
		if json.Unmarshal(b, &query) != nil || query.MarketplacePath != f.marketPath || query.PluginName != "zensu" || f.detail == nil {
			return errors.New("private plugin error")
		}
		reply = map[string]any{"plugin": f.detail}
	case "config/batchWrite":
		f.writes++
		if f.beforeWrite != nil {
			f.beforeWrite()
		}
		var batch struct {
			ExpectedVersion  string
			ReloadUserConfig bool
			Edits            []struct{ KeyPath, Value, MergeStrategy string }
		}
		b, _ := json.Marshal(params)
		if err := json.Unmarshal(b, &batch); err != nil {
			return err
		}
		if batch.ExpectedVersion != f.revision {
			return errors.New("conflict")
		}
		if !batch.ReloadUserConfig || len(batch.Edits) != 2 {
			return errors.New("unexpected batch")
		}
		for i, e := range batch.Edits {
			h := &f.hooks[i]
			if e.KeyPath != "hooks.state.\""+h.Key+"\".trusted_hash" || e.MergeStrategy != "upsert" || e.Value != h.CurrentHash {
				return errors.New("unexpected edit")
			}
			if !f.skipSave {
				h.TrustStatus = "trusted"
				a, b, _ := strings.Cut(h.CurrentHash, "/")
				f.state[h.Key] = map[string]any{"trusted_hash": a, "trusted_content_hash": b}
			}
		}
		reply = map[string]any{"status": "ok", "version": "v3", "filePath": filepath.Join(f.home, "config.toml")}
	default:
		return errors.New("unexpected request")
	}
	b, err := json.Marshal(reply)
	if err != nil || result == nil {
		return err
	}
	return json.Unmarshal(b, result)
}

func setupReview(t *testing.T) *fixture {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{
		reviewer: reviewer{home: home, cwd: home}, state: make(map[string]map[string]any), settings: map[string]any{"enabled": true}, revision: "v1",
	}
	f.marketPath = testMarketplace(t)
	f.marketplaces = []map[string]any{marketEntry(f.marketPath)}
	f.connect = func(_ context.Context, home, cwd string) (server, error) {
		if home != f.home || cwd != f.cwd {
			t.Fatal("wrong Codex profile or workspace")
		}
		if f.opens != f.closes {
			t.Fatal("stale server retained")
		}
		f.opens++
		if f.opens == 2 && f.beforeCheck != nil {
			f.beforeCheck()
		}
		return fakeServer{f}, nil
	}
	root := filepath.Join(home, "plugins/cache/zensu/zensu/1.1.0")
	command := "bash \"${CLAUDE_PLUGIN_ROOT}/hooks/start.sh\""
	handlers := []map[string]string{}
	for i, status := range []string{"modified", "untrusted", "trusted", "modified", "modified"} {
		handlers = append(handlers, map[string]string{"type": "command", "command": command})
		enabled, managed := i != 3, i == 4
		f.hooks = append(f.hooks, hook{
			Key: fmt.Sprintf("%s:%s:session_start:0:%d", pluginID, hookSpec, i), PluginID: pluginID, Source: "plugin", SourcePath: filepath.Join(root, hookSpec),
			EventName: "sessionStart", HandlerType: "command", Command: "bash \"" + root + "/hooks/start.sh\"", Enabled: &enabled, IsManaged: &managed, TrustStatus: status,
			CurrentHash: fmt.Sprintf("sha256:%064d/sha256:%064d", i, i+10),
		})
	}
	foreign := f.hooks[0]
	foreign.PluginID = "zensu@other"
	foreign.Key = strings.Replace(foreign.Key, pluginID, foreign.PluginID, 1)
	f.hooks = append(f.hooks, foreign)
	spec, _ := json.Marshal(map[string]any{"hooks": map[string]any{"SessionStart": []any{map[string]any{"hooks": handlers}}}})
	f.files = map[string][]byte{hookSpec: spec, "hooks/start.sh": []byte("echo new\n"), "README.md": []byte("current\n")}
	for n, v := range f.files {
		p := filepath.Join(root, n)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, v, 0600); err != nil {
			t.Fatal(err)
		}
	}
	f.previous = func(context.Context, string) (string, error) { return "1.0.0", nil }
	f.fetch = func(_ context.Context, v string) (Release, error) {
		switch v {
		case "1.1.0":
			return Release{Version: v, Files: f.files}, nil
		case "1.0.0", "0.9.0":
			return Release{Version: v, Files: map[string][]byte{hookSpec: spec, "hooks/start.sh": []byte("echo old\n"), "README.md": []byte("old\n")}}, nil
		}
		return Release{}, errors.New("unexpected release")
	}
	return f
}

func (f *fixture) run(input string, o Options) error {
	return f.review(context.Background(), o, strings.NewReader(input), &f.output)
}

func testMarketplace(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "München + Test & 50% #東京", ".agents", "plugins")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "marketplace.json")
	if err := os.WriteFile(file, []byte(`{"name":"zensu","plugins":[{"name":"zensu"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	return file
}

func marketEntry(path string) map[string]any {
	return map[string]any{"name": "zensu", "path": path, "plugins": []map[string]any{{
		"id": "zensu@zensu", "name": "zensu", "installed": true, "enabled": true, "localVersion": "1.1.0",
	}}}
}

func (f *fixture) wantLink() string {
	return "codex://plugins/zensu?marketplacePath=" + url.QueryEscape(f.marketPath)
}

func TestDesktopLinkUsesLocalMarketplace(t *testing.T) {
	f := setupDesktop(t)
	other := marketEntry(testMarketplace(t))
	other["name"] = "other"
	f.marketplaces = append([]map[string]any{other}, f.marketplaces...)
	var opened string
	if err := f.run("trust\n", Options{OpenURL: func(link string) error { opened = link; f.desktopClick(t); return nil }}); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(opened)
	if err != nil || u.Scheme != "codex" || u.Host != "plugins" || u.Path != "/zensu" ||
		u.Fragment != "" || len(u.Query()) != 1 || u.Query().Get("marketplacePath") != f.marketPath {
		t.Fatalf("incorrect local plugin URL %q", opened)
	}
	if f.marketLists != 1 || !strings.Contains(f.output.String(), opened) || strings.Contains(f.output.String(), f.marketPath) {
		t.Fatal("expected only the encoded link in the terminal")
	}
	// A new review must pick up a relocated marketplace, including in link-only mode.
	f.hooks[0].TrustStatus = "modified"
	f.marketPath = testMarketplace(t)
	f.detail["marketplacePath"] = f.marketPath
	f.marketplaces = []map[string]any{marketEntry(f.marketPath)}
	f.output.Reset()
	if err := f.run("", Options{}); err != nil || f.marketLists != 2 || f.writes != 0 || !strings.Contains(f.output.String(), f.wantLink()) {
		t.Fatal("link-only review did not discover the new location")
	}
}

func TestMissingMarketplacePreventsHandoff(t *testing.T) {
	for _, mode := range []string{"error", "empty", "wrong-market", "wrong-id", "uninstalled", "old-version", "relative", "wrong-file", "missing", "ambiguous"} {
		t.Run(mode, func(t *testing.T) {
			f := setupDesktop(t)
			m := f.marketplaces[0]
			p := m["plugins"].([]map[string]any)[0]
			switch mode {
			case "error":
				f.marketplaces = nil
			case "empty":
				f.marketplaces = []map[string]any{}
			case "wrong-market":
				m["name"] = "other"
			case "wrong-id":
				p["id"] = "zensu@other"
			case "uninstalled":
				p["installed"] = false
			case "old-version":
				p["localVersion"] = "1.0.0"
			case "relative":
				m["path"] = "marketplace.json"
			case "wrong-file":
				m["path"] = filepath.Join(f.home, "plugins/cache/zensu/zensu/1.1.0/README.md")
			case "missing":
				m["path"] = filepath.Join(f.home, "missing", "marketplace.json")
			case "ambiguous":
				f.marketplaces = append(f.marketplaces, marketEntry(testMarketplace(t)))
			}
			if err := f.run("trust\n", Options{OpenURL: func(string) error {
				t.Fatal("unexpected launch")
				return nil
			}}); err == nil || !strings.Contains(err.Error(), "marketplace") || strings.Contains(err.Error(), "private") {
				t.Fatalf("unexpected error: %v", err)
			}
			out := f.output.String()
			if f.writes != 0 || strings.Contains(out, "Verified 2") ||
				strings.Contains(out, "codex://") || strings.Contains(out, "private discovery error") {
				t.Fatalf("unsafe fallback: %s", out)
			}
		})
	}
}

func TestScopedSingleConfirmation(t *testing.T) {
	f := setupReview(t)
	f.beforeCheck = func() {
		f.revision = "v2"
		f.state[f.hooks[5].Key] = map[string]any{"enabled": false}
	}
	if err := f.run("2\ndiff\ntrust\n", Options{Terminal: true, From: "0.9.0"}); err != nil {
		t.Fatal(err)
	}
	if f.writes != 1 || f.opens != 3 || f.closes != 3 || f.marketLists != 0 {
		t.Fatalf("writes %d, opened %d closed %d", f.writes, f.opens, f.closes)
	}
	out := f.output.String()
	for _, match := range []string{"0.9.0", "1.1.0", "-echo old", "+echo new", "README.md", "disabled", "managed", "Verified 2"} {
		if !strings.Contains(out, match) {
			t.Errorf("missing %q in %s", match, out)
		}
	}
	for _, hidden := range []string{"zensu@other", "sha256:", f.home} {
		if strings.Contains(out, hidden) {
			t.Errorf("exposed %s", hidden)
		}
	}
}

func TestNoUnattendedApproval(t *testing.T) {
	for _, answer := range []string{"", "trust", "\n", "yes\n", "trust all\n", "TRUST\n", "0\n", "diff\n\n"} {
		f := setupReview(t)
		if err := f.run(answer, Options{Terminal: true}); err != nil || f.writes != 0 {
			t.Errorf("input %q writes %d error %v", answer, f.writes, err)
		}
	}
	f := setupReview(t)
	if err := f.run("trust\n", Options{Preview: true, Diff: true}); err != nil || f.writes != 0 || !strings.Contains(f.output.String(), "+echo new") {
		t.Fatal(err)
	}
	if isTerminal(strings.NewReader("trust\n")) || isTerminal(io.Discard) {
		t.Fatal("redirected I/O is not interactive")
	}
	f = setupReview(t)
	f.hooks[0].TrustStatus = "trusted"
	f.hooks[1].TrustStatus = "trusted"
	if err := f.run("trust\n", Options{}); err != nil || f.writes != 0 || f.opens != 1 || f.marketLists != 0 {
		t.Fatal("no pending hooks must not prompt")
	}
}

func TestFailClosedBeforeWriting(t *testing.T) {
	for name, change := range map[string]func(*fixture){
		"wrong owner":      func(f *fixture) { f.hooks[0].PluginID = "zensu@other" },
		"key injection":    func(f *fixture) { f.hooks[0].Key += "\".other" },
		"invalid hash":     func(f *fixture) { f.hooks[0].CurrentHash = "missing" },
		"new hash":         func(f *fixture) { f.hooks[0].CurrentHash = f.hooks[1].CurrentHash },
		"already granted":  func(f *fixture) { f.hooks[0].TrustStatus = "trusted" },
		"command changed":  func(f *fixture) { f.hooks[0].Command = "other" },
		"source changed":   func(f *fixture) { f.hooks[0].Source = "user" },
		"path changed":     func(f *fixture) { f.hooks[0].SourcePath = filepath.Join(f.home, "hooks/hooks.json") },
		"missing":          func(f *fixture) { f.hooks = f.hooks[1:] },
		"duplicate":        func(f *fixture) { f.hooks[0].Key = f.hooks[1].Key },
		"disabled":         func(f *fixture) { *f.hooks[0].Enabled = false },
		"missing metadata": func(f *fixture) { f.hooks[0].IsManaged = nil },
		"plugin settings":  func(f *fixture) { f.settings["enabled"] = false; f.revision = "v2" },
		"trust settings": func(f *fixture) {
			f.state[f.hooks[0].Key] = map[string]any{"trusted_content_hash": "different"}
			f.revision = "v2"
		},
		"installed file changed": func(f *fixture) {
			if err := os.WriteFile(filepath.Join(filepath.Dir(f.hooks[0].SourcePath), "start.sh"), []byte("echo bad\n"), 0600); err != nil {
				panic(err)
			}
		},
		"unexpected file": func(f *fixture) {
			if err := os.WriteFile(filepath.Join(filepath.Dir(f.hooks[0].SourcePath), "extra"), nil, 0600); err != nil {
				panic(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := setupReview(t)
			f.beforeCheck = func() { change(f) }
			if err := f.run("trust\n", Options{Terminal: true}); err == nil || f.writes != 0 {
				t.Fatalf("writes %d error %v", f.writes, err)
			}
		})
	}
}

func TestWriteFailureDoesNotRetry(t *testing.T) {
	for _, conflict := range []bool{true, false} {
		f := setupReview(t)
		if conflict {
			f.beforeWrite = func() { f.revision = "v2" }
		} else {
			f.skipSave = true
		}
		if err := f.run("trust\n", Options{Terminal: true}); err == nil || f.writes != 1 || strings.Contains(f.output.String(), "Verified 2") {
			t.Fatalf("writes %d error %v", f.writes, err)
		}
	}
}

func TestIncompleteOrUnverifiedReviewNeverPrompts(t *testing.T) {
	for name, change := range map[string]func(*fixture){
		"foreign owner":     func(f *fixture) { f.hooks[0].PluginID = "other@zensu" },
		"user hook":         func(f *fixture) { f.hooks[0].Source = "user" },
		"missing handler":   func(f *fixture) { f.hooks = f.hooks[1:] },
		"duplicate handler": func(f *fixture) { f.hooks[1] = f.hooks[0] },
		"key injection":     func(f *fixture) { f.hooks[0].Key += "\".enabled" },
		"altered command":   func(f *fixture) { f.hooks[0].Command = "unexpected" },
		"altered matcher":   func(f *fixture) { m := ".*"; f.hooks[0].Matcher = &m },
		"missing revision":  func(f *fixture) { f.revision = "" },
		"different release": func(f *fixture) { f.files["README.md"] = []byte("unexpected") },
		"no release": func(f *fixture) {
			f.fetch = func(context.Context, string) (Release, error) { return Release{}, errors.New("unavailable") }
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := setupReview(t)
			change(f)
			if err := f.run("trust\n", Options{}); err == nil || f.writes != 0 || strings.Contains(f.output.String(), "Type trust") {
				t.Fatalf("unexpected prompt or result %v", err)
			}
		})
	}
}

func TestSymlinkWithIdenticalContentsRejected(t *testing.T) {
	f := setupReview(t)
	readme := filepath.Join(filepath.Dir(filepath.Dir(f.hooks[0].SourcePath)), "README.md")
	if err := os.Rename(readme, readme+".copy"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(readme+".copy", readme); err != nil {
		t.Skip(err)
	}
	f.files["README.md.copy"] = f.files["README.md"]
	if err := f.run("trust\n", Options{}); err == nil || f.writes != 0 {
		t.Fatal("accepted symlink")
	}
}

func TestFirstReviewAndInvalidBaseline(t *testing.T) {
	f := setupReview(t)
	f.previous = func(context.Context, string) (string, error) { return "", nil }
	if err := f.run("", Options{Preview: true, Diff: true}); err != nil || !strings.Contains(f.output.String(), "Showing the full plugin") || !strings.Contains(f.output.String(), "+echo new") {
		t.Fatalf("first review: %s, %v", f.output.String(), err)
	}
	for _, v := range []string{"1.1.0", "2.0.0"} {
		if err := f.run("trust\n", Options{From: v}); err == nil || f.writes != 0 {
			t.Errorf("accepted baseline %s", v)
		}
	}
}

func TestFreshReadMustConfirmSavedHashes(t *testing.T) {
	f := setupReview(t)
	connect := f.connect
	f.connect = func(ctx context.Context, home, cwd string) (server, error) {
		if f.writes == 1 {
			delete(f.state, f.hooks[0].Key)
		}
		return connect(ctx, home, cwd)
	}
	if err := f.run("trust\n", Options{Terminal: true}); err == nil || f.writes != 1 || !strings.Contains(err.Error(), "verification failed") {
		t.Fatalf("unexpected result %v", err)
	}
}

func TestJSONReviewCannotGrantTrust(t *testing.T) {
	f := setupReview(t)
	if err := f.run("trust\n", Options{JSON: true, Diff: true}); err != nil {
		t.Fatal(err)
	}
	var report struct {
		Plugin, Version, From, Diff string
		Pending                     int
		Preview                     bool
		Changes                     []change
		Hooks                       []struct{ Event, Command, Status string }
	}
	if err := json.Unmarshal(f.output.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if f.writes != 0 || !report.Preview || report.Plugin != pluginID || report.Version != "1.1.0" || report.From != "1.0.0" || report.Pending != 2 || len(report.Hooks) != 5 || len(report.Changes) != 2 || !strings.Contains(report.Diff, "-echo old") {
		t.Fatal("wrong preview or unexpected approval")
	}
	if strings.Contains(f.output.String(), f.home) || strings.Contains(f.output.String(), "sha256:") || strings.Contains(f.output.String(), "zensu@other") {
		t.Fatal("unexpected private or foreign hook data")
	}
}
