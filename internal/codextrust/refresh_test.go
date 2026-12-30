//go:build unix

package codextrust

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// The CLI opens an independent, short-lived connection to the shared daemon.
// Exercise the real WebSocket transport and never use the user's Codex home.
type daemonProbe struct {
	connects, lists, reloads atomic.Int32
}

func startDaemonProbe(t *testing.T, f *fixture, mode string) *daemonProbe {
	t.Helper()
	// Unix socket names have small length limits. Codex also uses a symlink
	// from a potentially long home directory to a private short path.
	short, err := os.MkdirTemp("/tmp", "zct-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(short) })
	path := filepath.Join(short, "socket")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	dir := filepath.Join(f.home, "app-server-control")
	if err = os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(path, filepath.Join(dir, "app-server-control.sock")); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if mode == "unsafe" {
		if err = os.Chmod(short, 0777); err != nil {
			t.Fatal(err)
		}
	}

	// Separate the peer's snapshot from the fixture mutated by the stdio client.
	host := &fixture{reviewer: f.reviewer, revision: f.revision, hooks: slices.Clone(f.hooks), settings: f.settings, state: map[string]map[string]any{}}
	for i, h := range host.hooks[:2] {
		host.hooks[i].TrustStatus = "trusted"
		a, b, _ := strings.Cut(h.CurrentHash, "/")
		host.state[h.Key] = map[string]any{"trusted_hash": a, "trusted_content_hash": b}
	}
	if mode == "stale" {
		host.revision = "other"
	}
	if mode == "another-profile" {
		host.home = filepath.Join(f.home, "other")
	}
	probe := new(daemonProbe)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		probe.connects.Add(1)
		upgrader := websocket.Upgrader{}
		c, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		for {
			var req struct {
				ID     int
				Method string
				Params json.RawMessage
			}
			if c.ReadJSON(&req) != nil {
				return
			}
			var reply any = map[string]any{}
			switch req.Method {
			case "initialize":
				if mode == "peer-request" {
					c.WriteJSON(map[string]any{"id": req.ID, "method": "approval/request", "result": reply})
					return
				}
				c.WriteJSON(map[string]any{"method": "notification"})
			case "initialized":
				continue
			case "config/read", "hooks/list":
				if (fakeServer{host}).Call(req.Method, nil, &reply) != nil {
					return
				}
			case "thread/loaded/list":
				page := probe.lists.Add(1)
				var params struct {
					Limit  int
					Cursor string
				}
				if json.Unmarshal(req.Params, &params) != nil || params.Limit != 1 {
					t.Error("expected a loaded chat probe with limit 1")
					return
				}
				reply = map[string]any{"data": []string{"private-thread-id"}, "nextCursor": "more"}
				switch mode {
				case "empty":
					reply = map[string]any{"data": []string{}}
				case "unsupported":
					c.WriteJSON(map[string]any{"id": req.ID, "error": map[string]string{"message": "private daemon error"}})
					return
				case "missing-data":
					reply = map[string]any{}
				case "bad-id":
					reply = map[string]any{"data": []string{" "}}
				case "more", "loop":
					if page == 1 || mode == "loop" {
						reply = map[string]any{"data": []string{}, "nextCursor": "private-next"}
					} else if params.Cursor != "private-next" {
						t.Error("did not follow the cursor")
						return
					}
				}
			case "config/batchWrite":
				probe.reloads.Add(1)
				var batch struct {
					ExpectedVersion  string
					ReloadUserConfig bool
					Edits            []json.RawMessage
				}
				if json.Unmarshal(req.Params, &batch) != nil || batch.Edits == nil || len(batch.Edits) != 0 || !batch.ReloadUserConfig || batch.ExpectedVersion != host.revision {
					t.Error("the shared process should only receive a guarded, empty reload")
					return
				}
				if mode == "refused" {
					c.WriteJSON(map[string]any{"id": req.ID, "error": map[string]string{"message": "private daemon error"}})
					return
				}
				if mode == "changed" {
					host.hooks[0].TrustStatus = "modified"
				}
				reply = map[string]string{"status": "ok", "filePath": filepath.Join(host.home, "config.toml")}
			default:
				t.Errorf("unexpected live request %s", req.Method)
				return
			}
			if c.WriteJSON(map[string]any{"id": req.ID, "result": reply}) != nil {
				return
			}
		}
	})}
	go srv.Serve(listener)
	t.Cleanup(func() { srv.Close() })
	return probe
}

func TestRefreshVerifiedChats(t *testing.T) {
	f := setupReview(t)
	d := startDaemonProbe(t, f, "ok")
	opts := Options{OpenURL: func(string) error { t.Fatal("unexpected Desktop launch"); return nil }}
	for i := int32(1); i <= 2; i++ {
		input := "trust\n"
		if i == 2 {
			input = ""
		}
		f.output.Reset()
		if err := f.run(input, opts); err != nil {
			t.Fatal(err)
		}
		if f.writes != 1 || d.lists.Load() != i || d.reloads.Load() != i || !strings.Contains(f.output.String(), "server reloaded") ||
			strings.Contains(f.output.String(), "private-thread-id") || !strings.Contains(f.output.String(), f.wantLink()) {
			t.Fatalf("attempt %d, trust writes %d, reloads %d: %s", i, f.writes, d.reloads.Load(), f.output.String())
		}
	}
	for _, o := range []Options{{Preview: true}, {JSON: true}} {
		if err := f.run("", o); err != nil {
			t.Fatal(err)
		}
	}
	if d.connects.Load() != 2 || f.marketLists != 2 {
		t.Fatal("a preview connected to the daemon or queried the marketplace")
	}
}

func TestLoadedChatOnLaterPage(t *testing.T) {
	f := setupReview(t)
	d := startDaemonProbe(t, f, "more")
	if err := f.run("trust\n", Options{}); err != nil {
		t.Fatal(err)
	}
	if d.lists.Load() != 2 || d.reloads.Load() != 1 || strings.Contains(f.output.String(), "private-next") {
		t.Fatal("expected a reload after finding a loaded chat on the next page")
	}
}

func TestIdleDaemonOffersDesktopOnApprovalAndRetry(t *testing.T) {
	f := setupReview(t)
	d := startDaemonProbe(t, f, "empty")
	var links []string
	opts := Options{OpenURL: func(url string) error {
		if f.opens != f.closes || f.writes != 1 {
			t.Fatal("opened before verification")
		}
		links = append(links, url)
		return os.ErrNotExist
	}}
	for i, input := range []string{"trust\n", ""} {
		f.output.Reset()
		if err := f.run(input, opts); err != nil {
			t.Fatal(err)
		}
		if f.writes != 1 || d.reloads.Load() != 0 || d.lists.Load() != int32(i+1) || len(links) != i+1 || links[i] != f.wantLink() {
			t.Fatalf("unexpected writes, reloads or links: %d %d %v", f.writes, d.reloads.Load(), links)
		}
		for _, want := range []string{"no loaded chats", links[i], "off and back on", "next message"} {
			if !strings.Contains(f.output.String(), want) {
				t.Errorf("missing %q in %s", want, f.output.String())
			}
		}
	}
	f.output.Reset()
	if err := f.run("", Options{}); err != nil || !strings.Contains(f.output.String(), links[0]) || strings.Contains(f.output.String(), "server reloaded") {
		t.Fatal("manual fallback should print the link without claiming a reload")
	}
}

func TestNoDaemonContactBeforeVerification(t *testing.T) {
	f := setupReview(t)
	d := startDaemonProbe(t, f, "ok")
	for _, o := range []Options{{Preview: true}, {JSON: true}, {}} {
		o.OpenURL = func(string) error { t.Fatal("preview or cancellation opened Desktop"); return nil }
		if err := f.run("\n", o); err != nil {
			t.Fatal(err)
		}
	}
	f.skipSave = true
	if err := f.run("trust\n", Options{OpenURL: func(string) error { t.Fatal("failed verification opened Desktop"); return nil }}); err == nil {
		t.Fatal("expected a failed read-back")
	}
	if d.connects.Load() != 0 || f.marketLists != 0 {
		t.Fatal("unverified approvals reached the daemon or triggered marketplace discovery")
	}
}

func TestReloadFailureKeepsApprovals(t *testing.T) {
	for _, mode := range []string{"missing", "unsafe", "stale", "another-profile", "peer-request", "refused", "changed", "unsupported", "missing-data", "bad-id", "loop"} {
		t.Run(mode, func(t *testing.T) {
			f := setupReview(t)
			d := new(daemonProbe)
			if mode != "missing" {
				d = startDaemonProbe(t, f, mode)
			}
			var links []string
			if err := f.run("trust\n", Options{OpenURL: func(link string) error {
				links = append(links, link)
				return nil
			}}); err != nil {
				t.Fatal(err)
			}
			output := f.output.String()
			if f.writes != 1 || !strings.Contains(output, "Could not confirm a reload") || strings.Contains(output, "private daemon error") ||
				!slices.Equal(links, []string{f.wantLink()}) || !strings.Contains(output, links[0]) {
				t.Fatalf("writes %d, output %s", f.writes, output)
			}
			want := int32(0)
			if mode == "refused" || mode == "changed" {
				want = 1
			}
			if d.reloads.Load() != want || mode == "unsafe" && d.connects.Load() != 0 || mode == "loop" && d.lists.Load() != 2 {
				t.Fatal("unexpected live reload")
			}
		})
	}
}

func TestRefreshCancelled(t *testing.T) {
	f := setupReview(t)
	startDaemonProbe(t, f, "ok")
	ctx, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	cancel()
	if err := f.refresh(ctx, snapshot{}, &f.output, func(string) error {
		t.Fatal("cancelled refresh opened Desktop")
		return nil
	}); err != nil || strings.Contains(f.output.String(), "server reloaded") {
		t.Fatal("unexpected cancelled refresh result")
	}
}
