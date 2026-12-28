package codextrust

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"time"

	"github.com/MKITConsulting/zensu-cli/internal/version"
)

// Each review phase owns a short-lived stdio server. Calls are sequential.
type appServer struct {
	ctx   context.Context
	cmd   *exec.Cmd
	in    io.WriteCloser
	out   io.ReadCloser
	lines *bufio.Scanner
	id    int
}

func openServer(ctx context.Context, home, cwd string) (server, error) {
	return startServer(ctx, home, cwd, exec.CommandContext(ctx, "codex", "app-server"))
}

func startServer(ctx context.Context, home, cwd string, cmd *exec.Cmd) (server, error) {
	cmd.Dir = cwd
	cmd.Env = append(cmd.Environ(), "CODEX_HOME="+home)
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, errors.New("could not open Codex input")
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return nil, errors.New("could not open Codex output")
	}
	// Leave stderr disconnected. Diagnostics and RPC errors can contain
	// private configuration values.
	if err := cmd.Start(); err != nil {
		return nil, errors.New("could not start codex app-server. Check that Codex is on PATH")
	}
	s := &appServer{ctx: ctx, cmd: cmd, in: in, out: out, lines: bufio.NewScanner(out)}
	s.lines.Buffer(nil, 16<<20)
	params := map[string]any{
		"clientInfo":   map[string]string{"name": "zensu-cli", "version": version.Version},
		"capabilities": map[string]bool{"experimentalApi": true},
	}
	if err := s.Call("initialize", params, nil); err != nil {
		s.Close()
		return nil, err
	}
	if _, err := io.WriteString(in, "{\"method\":\"initialized\"}\n"); err != nil {
		s.Close()
		return nil, errors.New("could not initialize Codex")
	}
	return s, nil
}

func (s *appServer) Call(method string, params, result any) error {
	if err := s.ctx.Err(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(s.ctx, time.Minute)
	defer cancel()
	// An npm launcher can leave its child holding the other pipe ends.
	// Close our ends too so the request cannot hang on a blocked read/write.
	stop := context.AfterFunc(ctx, func() {
		s.cmd.Process.Kill()
		s.in.Close()
		s.out.Close()
	})
	defer stop()

	s.id++
	req := map[string]any{"id": s.id, "method": method, "params": params}
	if err := json.NewEncoder(s.in).Encode(req); err != nil {
		return fmt.Errorf("could not send Codex %s request", method)
	}
	for s.lines.Scan() {
		var msg struct {
			ID     *int
			Method string
			Result json.RawMessage
			Error  json.RawMessage
		}
		if err := json.Unmarshal(s.lines.Bytes(), &msg); err != nil {
			return fmt.Errorf("invalid Codex %s response", method)
		}
		if msg.Method != "" && msg.ID == nil {
			continue // notification
		}
		// Never answer a server-initiated request or accept an out-of-order reply.
		if msg.Method != "" || msg.ID == nil || *msg.ID != s.id || msg.Error != nil ||
			len(msg.Result) == 0 || msg.Result[0] != '{' {
			return fmt.Errorf("Codex %s failed. Check /hooks and your Codex version", method)
		}
		if result != nil && json.Unmarshal(msg.Result, result) != nil {
			return fmt.Errorf("invalid Codex %s result", method)
		}
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return fmt.Errorf("Codex closed the connection during %s", method)
}

func (s *appServer) Close() {
	s.in.Close()
	timer := time.AfterFunc(2*time.Second, func() { s.cmd.Process.Kill() })
	defer timer.Stop()
	s.cmd.Wait()
}
