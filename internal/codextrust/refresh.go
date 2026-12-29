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
	"time"

	"github.com/gorilla/websocket"
)

// Only notify an existing daemon after a fresh process has independently
// verified the approvals. Never retry the approval write on another server.
func (r reviewer) refresh(ctx context.Context, verified snapshot, out io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if r.reload(ctx, verified) {
		_, err := fmt.Fprintln(out, "The shared Codex server reloaded its configuration. Previously registered chats on this server can refresh Zensu on your next message.")
		return err
	}
	_, err := fmt.Fprintln(out, "Could not confirm a reload on the shared Codex server. Saved approvals remain valid. Fully close and resume any chat still using the old plugin.")
	return err
}

func (r reviewer) reload(ctx context.Context, verified snapshot) bool {
	s, err := openShared(ctx, r.home)
	if err != nil {
		return false
	}
	defer s.Close()
	// Check the profile, hook identities and version before asking the live
	// process to reload. The daemon never receives an edit or a trusted hash.
	current, err := r.snapshot(s)
	if err != nil || !reflect.DeepEqual(current, verified) {
		return false
	}
	var result struct{ Status, FilePath string }
	params := map[string]any{"expectedVersion": current.revision, "edits": []any{}, "reloadUserConfig": true}
	if s.Call("config/batchWrite", params, &result) != nil || result.Status != "ok" || result.FilePath != filepath.Join(r.home, "config.toml") {
		return false
	}
	after, err := r.snapshot(s)
	return err == nil && reflect.DeepEqual(after.inventory, verified.inventory)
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
