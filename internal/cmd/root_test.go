package cmd

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/MKITConsulting/zensu-cli/internal/version"
)

func TestNewRootCmd_RegistersSubcommands(t *testing.T) {
	root := NewRootCmd()
	want := map[string]bool{"auth": false, "products": false, "features": false, "mocks": false, "design": false}
	for _, c := range root.Commands() {
		if _, ok := want[c.Name()]; ok {
			want[c.Name()] = true
		}
	}
	for name, found := range want {
		if !found {
			t.Errorf("root command missing subcommand %q", name)
		}
	}
}

func TestNewRootCmd_HasAPIURLFlag(t *testing.T) {
	root := NewRootCmd()
	if root.PersistentFlags().Lookup("api-url") == nil {
		t.Error("root should expose persistent --api-url flag")
	}
}

func TestNewRootCmd_EveryLeafDeclaresItsArguments(t *testing.T) {
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		if !c.HasSubCommands() {
			if c.Args == nil {
				t.Errorf("%s sets no Args validator, so cobra silently drops stray positional arguments", c.CommandPath())
			}
			return
		}
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(NewRootCmd())
}

func TestLeafCommands_RejectStrayArgumentsBeforeAnyRequest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s %s: a stray argument must fail before any request", r.Method, r.URL.Path)
	}))
	defer srv.Close()

	cases := []struct {
		group func(*Factory) *cobra.Command
		sub   string
		args  []string
		stray string
	}{
		{NewAuthCmd, "login", []string{"https://zensu.example.com", "--with-token", "zsk_test"}, "https://zensu.example.com"},
		{NewAuthCmd, "status", []string{"me"}, "me"},
		{NewAuthCmd, "token", []string{"me"}, "me"},
		{NewAuthCmd, "logout", []string{"me"}, "me"},
		{NewDocCmd, "claude-md", []string{"full"}, "full"},
		{NewDocCmd, "claude-md-context", []string{"p1"}, "p1"},
		{NewFeaturesCmd, "list", []string{"--product", "p1", "planned"}, "planned"},
		{NewFeaturesCmd, "create", []string{"Login"}, "Login"},
		{NewGhostCmd, "scan", []string{"p1"}, "p1"},
		{NewJourneysCmd, "list", []string{"p1"}, "p1"},
		{NewJourneysCmd, "create", []string{"Checkout"}, "Checkout"},
		{NewJourneysCmd, "suggest", []string{"p1"}, "p1"},
		{NewKnowledgeCmd, "search", []string{"login flow"}, "login flow"},
		{NewKnowledgeCmd, "sources", []string{"p1"}, "p1"},
		{NewMetaCmd, "scaffold-agent", []string{"codex"}, "codex"},
		{NewMetaCmd, "suggest-workflow", []string{"p1"}, "p1"},
		{NewOrgCmd, "users", []string{"alice"}, "alice"},
		{NewPlanCmd, "list", []string{"open"}, "open"},
		{NewProductsCmd, "list", []string{"mine"}, "mine"},
		{NewProductsCmd, "create", []string{"--name", "Shop", "shop"}, "shop"},
		{NewProductsCmd, "vision-create", []string{"p1"}, "p1"},
		{NewPulseCmd, "start", []string{"p1"}, "p1"},
		{NewRoadmapCmd, "list", []string{"p1"}, "p1"},
		{NewRoadmapCmd, "create", []string{"Q3"}, "Q3"},
		{NewTiersCmd, "create", []string{"Pro"}, "Pro"},
		{NewTiersCmd, "list", []string{"p1"}, "p1"},
		{NewTiersCmd, "matrix", []string{"p1"}, "p1"},
		{NewWikiCmd, "list", []string{"p1"}, "p1"},
		{NewWikiCmd, "create", []string{"Getting started"}, "Getting started"},
		{NewWorkCmd, "create", []string{"Fix login"}, "Fix login"},
		{NewWorkCmd, "list", []string{"open"}, "open"},
		{NewWorkCmd, "claim", []string{"w1"}, "w1"},
		{NewWorkCmd, "questions", []string{"w1"}, "w1"},
		{NewWorkCmd, "policy get", []string{"p1"}, "p1"},
		{NewWorkCmd, "policy set", []string{"strict"}, "strict"},
		{NewWorkCmd, "repositories list", []string{"p1"}, "p1"},
		{NewWorkCmd, "repositories add", []string{"https://example.com/acme/shop"}, "https://example.com/acme/shop"},
	}
	for _, tc := range cases {
		f, out := testFactory(srv)
		group := tc.group(f)
		path := group.Name() + " " + tc.sub
		t.Run(path, func(t *testing.T) {
			err := runCmd(t, group, append(strings.Fields(tc.sub), tc.args...)...)
			want := fmt.Sprintf("unknown command %q for %q", tc.stray, path)
			if err == nil || err.Error() != want {
				t.Fatalf("err = %v, want %q", err, want)
			}
			if out.Len() != 0 {
				t.Errorf("printed %q before rejecting the stray argument", out.String())
			}
		})
	}
}

func TestVersionString(t *testing.T) {
	if !strings.Contains(version.String(), version.Version) {
		t.Errorf("version.String() %q should contain Version %q", version.String(), version.Version)
	}
}

func findZshCompletion(root *cobra.Command) *cobra.Command {
	for _, c := range root.Commands() {
		if c.Name() != "completion" {
			continue
		}
		for _, sub := range c.Commands() {
			if sub.Name() == "zsh" {
				return sub
			}
		}
	}
	return nil
}

func TestNewRootCmd_CompletionZshHelpHasMacOSSetup(t *testing.T) {
	zsh := findZshCompletion(NewRootCmd())
	if zsh == nil {
		t.Fatal("completion zsh subcommand not found")
	}
	for _, want := range []string{"macOS", "compinit", "zcompdump"} {
		if !strings.Contains(zsh.Long, want) {
			t.Errorf("completion zsh help should mention %q", want)
		}
	}
}

func TestNewRootCmd_CompletionStillGenerates(t *testing.T) {
	var buf bytes.Buffer
	if err := NewRootCmd().GenZshCompletion(&buf); err != nil {
		t.Fatalf("GenZshCompletion: %v", err)
	}
	if !strings.Contains(buf.String(), "#compdef") {
		t.Error("generated zsh completion should still contain #compdef")
	}
}

func TestTrustedAuthHosts_ParsesTheOperatorsList(t *testing.T) {
	if got := trustedAuthHosts(""); got != nil {
		t.Errorf("an unset variable must trust nothing beyond the API host itself, got %q", got)
	}
	if got := trustedAuthHosts("   ,  , "); got != nil {
		t.Errorf("a list of only separators and blanks must not widen trust, got %q", got)
	}
	got := trustedAuthHosts(" auth.example , ,sso.example ")
	if len(got) != 2 || got[0] != "auth.example" || got[1] != "sso.example" {
		t.Errorf("each host must be trimmed and empty entries dropped, got %q", got)
	}
}
