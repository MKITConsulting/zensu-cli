package codextrust

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Run the test executable as a stdio peer, including on Windows.
func TestCodexRPCPeer(t *testing.T) {
	if os.Getenv("ZENSU_TEST_CODEX_RPC") != "1" {
		return
	}
	dec := json.NewDecoder(os.Stdin)
	var init struct {
		ID     int
		Method string
		Params struct {
			Capabilities struct{ ExperimentalAPI bool }
		}
	}
	if dec.Decode(&init) != nil || init.ID != 1 || init.Method != "initialize" || !init.Params.Capabilities.ExperimentalAPI {
		os.Exit(1)
	}
	fmt.Println(`{"id":1,"result":{}}`)
	var ready struct{ Method string }
	if dec.Decode(&ready) != nil || ready.Method != "initialized" {
		os.Exit(2)
	}
	for {
		var req struct {
			ID     int
			Method string
			Params struct{ Mode string }
		}
		if dec.Decode(&req) != nil {
			os.Exit(0)
		}
		switch req.Params.Mode {
		case "fail":
			fmt.Println(`{"id":2,"error":{"message":"private host details"}}`)
		case "bad-id":
			fmt.Println(`{"id":999,"result":{}}`)
		case "peer-request":
			fmt.Println(`{"id":2,"method":"approval/request","result":{}}`)
		case "missing":
			fmt.Println(`{"id":2}`)
		case "null":
			fmt.Println(`{"id":2,"result":null}`)
		case "malformed":
			fmt.Println("private host details")
		case "hang":
			time.Sleep(time.Minute)
		default:
			fmt.Println(`{"method":"notification","params":{}}`)
			cwd, _ := os.Getwd()
			_ = json.NewEncoder(os.Stdout).Encode(map[string]any{
				"id":     req.ID,
				"result": map[string]string{"home": os.Getenv("CODEX_HOME"), "cwd": cwd, "method": req.Method},
			})
		}
	}
}

func testPeer(t *testing.T, ctx context.Context) (server, string, string) {
	t.Helper()
	home, cwd := t.TempDir(), t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestCodexRPCPeer$")
	cmd.Env = append(cmd.Environ(), "ZENSU_TEST_CODEX_RPC=1", "CODEX_HOME=wrong", "GORACE=atexit_sleep_ms=0")
	s, err := startServer(ctx, home, cwd, cmd)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s, home, cwd
}

func TestCodexRPCSequentialRequests(t *testing.T) {
	s, home, cwd := testPeer(t, t.Context())
	for _, method := range []string{"config/read", "hooks/list"} {
		var result struct{ Home, Cwd, Method string }
		if err := s.Call(method, struct{}{}, &result); err != nil {
			t.Fatal(err)
		}
		want, err := filepath.EvalSymlinks(cwd)
		if err != nil {
			t.Fatal(err)
		}
		got, err := filepath.EvalSymlinks(result.Cwd)
		if err != nil || got != want || result.Home != home || result.Method != method {
			t.Fatalf("unexpected response for %s: %+v", method, result)
		}
	}
	if err := s.Call("config/batchWrite", struct{}{}, nil); err != nil {
		t.Fatal(err)
	}
}

func TestCodexRPCRejectsUnexpectedReplies(t *testing.T) {
	for _, mode := range []string{"fail", "bad-id", "peer-request", "missing", "null", "malformed"} {
		t.Run(mode, func(t *testing.T) {
			s, _, _ := testPeer(t, t.Context())
			err := s.Call("config/batchWrite", map[string]string{"mode": mode}, nil)
			if err == nil || strings.Contains(err.Error(), "private host details") {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestCodexRPCCancellation(t *testing.T) {
	// Leave the process parent alive to exercise the request deadline itself.
	s, _, _ := testPeer(t, t.Context())
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	s.(*appServer).ctx = ctx
	done := make(chan error, 1)
	go func() { done <- s.Call("hooks/list", map[string]string{"mode": "hang"}, nil) }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("accepted response after cancellation")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Codex request did not stop after cancellation")
	}
}
