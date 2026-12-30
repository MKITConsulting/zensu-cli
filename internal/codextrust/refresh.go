package codextrust

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

type reloadStatus int

const (
	unconfirmed reloadStatus = iota
	noLoadedChats
	reloaded
)

// Only notify an existing daemon after a fresh process has independently
// verified the approvals. Never retry the approval write on another server.
func (r reviewer) refresh(ctx context.Context, verified snapshot, out io.Writer, openURL func(string) error) error {
	status := r.reload(ctx, verified)
	if ctx.Err() != nil {
		return nil
	}
	message := "Could not confirm a reload on the shared Codex server."
	switch status {
	case reloaded:
		message = "The shared Codex server reloaded its configuration."
	case noLoadedChats:
		message = "The shared Codex server has no loaded chats. Skipped the reload."
	}
	guidance := "Your Zensu approvals remain saved. To refresh open Desktop chats, turn Zensu off and back on in Plugins."
	if status == reloaded {
		guidance = "If Desktop uses a separate server, turn Zensu off and back on in Plugins."
	}
	if _, err := fmt.Fprintln(out, message+"\n"+guidance+"\nRegistered chats can pick up the new context on your next message."); err != nil {
		return err
	}
	link := r.desktopLink(ctx, verified.version)
	if ctx.Err() != nil {
		return nil
	}
	if link == "" {
		_, err := fmt.Fprintln(out, "Could not identify the local Zensu marketplace. Open Plugins in Desktop and select Zensu.")
		return err
	}
	if _, err := fmt.Fprintln(out, link); err != nil || status == reloaded || openURL == nil {
		return err
	}
	if err := openURL(link); err != nil {
		_, err := fmt.Fprintln(out, "Could not launch Codex Desktop. Use the link above or open Plugins and select Zensu.")
		return err
	}
	return nil
}

func (r reviewer) reload(ctx context.Context, verified snapshot) reloadStatus {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	s, err := openShared(ctx, r.home)
	if err != nil {
		return unconfirmed
	}
	defer s.Close()
	// Check the profile, hook identities and version before asking the live
	// process to reload. The daemon never receives an edit or a trusted hash.
	current, err := r.snapshot(s)
	if err != nil || !reflect.DeepEqual(current, verified) {
		return unconfirmed
	}
	loaded, err := hasLoadedChat(s)
	if err != nil {
		return unconfirmed
	}
	if !loaded {
		return noLoadedChats
	}
	var result struct{ Status, FilePath string }
	params := map[string]any{"expectedVersion": current.revision, "edits": []any{}, "reloadUserConfig": true}
	if s.Call("config/batchWrite", params, &result) != nil || result.Status != "ok" || result.FilePath != filepath.Join(r.home, "config.toml") {
		return unconfirmed
	}
	after, err := r.snapshot(s)
	if err != nil || !reflect.DeepEqual(after.inventory, verified.inventory) {
		return unconfirmed
	}
	return reloaded
}

// Desktop can run its own stdio server. A loaded thread proves only that
// this server is in use. Never read chat contents or report thread IDs.
func hasLoadedChat(s server) (bool, error) {
	params := map[string]any{"limit": 1}
	seen := make(map[string]bool)
	for len(seen) < 8 {
		var page struct {
			Data       []string
			NextCursor *string
		}
		if err := s.Call("thread/loaded/list", params, &page); err != nil {
			return false, err
		}
		if page.Data == nil {
			return false, errors.New("missing loaded chat list")
		}
		if len(page.Data) != 0 {
			if strings.TrimSpace(page.Data[0]) == "" {
				return false, errors.New("invalid loaded chat ID")
			}
			return true, nil
		}
		if page.NextCursor == nil {
			return false, nil
		}
		cursor := *page.NextCursor
		if cursor == "" || seen[cursor] {
			return false, errors.New("invalid loaded chat cursor")
		}
		seen[cursor] = true
		params["cursor"] = cursor
	}
	return false, errors.New("too many empty loaded chat pages")
}

// Codex uses WebSocket framing over its local control socket. Resolve the
// short-path symlink used on macOS and dial only the local Unix endpoint.
func openShared(ctx context.Context, home string) (*sharedServer, error) {
	dir := filepath.Join(home, "app-server-control")
	if !privateEndpoint(dir, os.ModeDir) {
		return nil, errors.New("no private Codex control directory")
	}
	socket, err := filepath.EvalSymlinks(filepath.Join(dir, "app-server-control.sock"))
	if err != nil || !privateEndpoint(filepath.Dir(socket), os.ModeDir) || !privateEndpoint(socket, os.ModeSocket) {
		return nil, errors.New("no private Codex socket")
	}
	dialer := websocket.Dialer{NetDialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	conn, _, err := dialer.DialContext(ctx, "ws://localhost/", nil)
	if err != nil {
		return nil, err
	}
	conn.SetReadLimit(16 << 20)
	deadline, _ := ctx.Deadline()
	conn.SetReadDeadline(deadline)
	conn.SetWriteDeadline(deadline)
	s := &sharedServer{conn: conn, stop: context.AfterFunc(ctx, func() { conn.Close() })}
	if s.Call("initialize", initializeParams(), nil) != nil || conn.WriteJSON(map[string]string{"method": "initialized"}) != nil {
		s.Close()
		return nil, errors.New("shared Codex initialization failed")
	}
	return s, nil
}

type sharedServer struct {
	conn *websocket.Conn
	stop func() bool
	id   int
}

func (s *sharedServer) Close() {
	s.stop()
	s.conn.Close()
}

func (s *sharedServer) Call(method string, params, result any) error {
	s.id++
	if err := s.conn.WriteJSON(map[string]any{"id": s.id, "method": method, "params": params}); err != nil {
		return err
	}
	for {
		kind, frame, err := s.conn.ReadMessage()
		if err != nil || kind != websocket.TextMessage {
			return errors.New("invalid shared Codex response")
		}
		if done, err := decodeReply(frame, s.id, method, result); done || err != nil {
			return err
		}
	}
}
