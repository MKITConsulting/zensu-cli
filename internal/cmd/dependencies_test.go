package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

const (
	depFeature      = "11111111-1111-4111-8111-111111111111"
	depPrerequisite = "22222222-2222-4222-8222-222222222222"
	depDependent    = "33333333-3333-4333-8333-333333333333"
	depID           = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	depOtherID      = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	depProduct      = "99999999-9999-4999-8999-999999999999"

	depFeaturePath = "/api/features/" + depFeature + "/dependencies"
	depItemPath    = depFeaturePath + "/" + depID
	depProductPath = "/api/products/" + depProduct + "/feature-dependencies"
	depResolvePath = "/api/features/resolve"

	depTruncationWarning = "warning: the server cut this list off, so dependencies are missing; \"zensu dependencies list --product <product-id>\" reads every dependency of the product\n"
	depCycleMessage      = "this dependency would close a cycle of requires dependencies: ZEN-7 requires ZEN-9 requires ZEN-12 requires ZEN-7"
)

func depFeatureView(id, ref, title, status, lifecycle string) map[string]any {
	return map[string]any{"id": id, "ref": ref, "slug": strings.ToLower(ref), "number": 7, "title": title, "status": status, "lifecycle": lifecycle}
}

func depEdge(id, dependent, prerequisite, kind string, blocking bool, note any, source string) map[string]any {
	return map[string]any{
		"id": id, "dependent_feature_id": dependent, "prerequisite_feature_id": prerequisite,
		"kind": kind, "note": note, "source": source, "ghost_scan_id": nil, "blocking": blocking,
		"created_at": "2026-12-01T10:00:00Z", "updated_at": "2026-12-02T10:00:00Z",
	}
}

func depEdgeWith(edge map[string]any, views map[string]map[string]any) map[string]any {
	for key, view := range views {
		edge[key] = view
	}
	return edge
}

func depListReply(truncated bool) map[string]any {
	return map[string]any{
		"depends_on": []map[string]any{
			depEdgeWith(depEdge(depID, depFeature, depPrerequisite, "requires", true, "needs the token table\nand the session cookie", "manual"),
				map[string]map[string]any{"feature": depFeatureView(depPrerequisite, "ZEN-7", "Session store", "in-progress", "active")}),
		},
		"required_by": []map[string]any{
			depEdgeWith(depEdge(depOtherID, depDependent, depFeature, "uses", false, nil, "ghost_scan"),
				map[string]map[string]any{"feature": depFeatureView(depDependent, "ZEN-19", "Checkout", "planned", "archived")}),
		},
		"truncated": truncated,
	}
}

func depCreatedRow(kind string, blocking bool, note any) map[string]any {
	return depEdgeWith(depEdge(depID, depFeature, depPrerequisite, kind, blocking, note, "manual"),
		map[string]map[string]any{"feature": depFeatureView(depPrerequisite, "ZEN-7", "Session store", "in-progress", "active")})
}

func depResolve(ids map[string]string) func(recordedRequest) fakeReply {
	return func(r recordedRequest) fakeReply {
		id, ok := ids[r.Query.Get("ref")]
		if !ok {
			return fakeReply{Status: http.StatusNotFound, Body: `{"code":"not_found","message":"feature not found"}`}
		}
		return fakeReply{Body: map[string]any{"id": id}}
	}
}

func depTableLines(out string) []string {
	var lines []string
	for _, line := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		lines = append(lines, strings.Join(strings.Fields(line), " "))
	}
	return lines
}

func depResolvedRefs(api *fakeAPI) []string {
	var refs []string
	for _, call := range api.calls() {
		if call.Path == depResolvePath {
			refs = append(refs, call.Query.Get("ref"))
		}
	}
	return refs
}

func depErrorOutput(t *testing.T, f *Factory, args ...string) string {
	t.Helper()
	cmd := NewDependenciesCmd(f)
	cmd.SetArgs(args)
	cmd.SetErr(&bytes.Buffer{})
	ran, err := cmd.ExecuteC()
	if err == nil {
		t.Fatalf("dependencies %s must fail", strings.Join(args, " "))
	}
	stderr := &bytes.Buffer{}
	WriteError(stderr, ran, args, err)
	return stderr.String()
}

func TestDependenciesList_PrintsBothDirectionsOfAFeature(t *testing.T) {
	for _, args := range [][]string{
		{"dependencies", "list", depFeature},
		{"deps", "list", "--feature", depFeature},
	} {
		t.Run(strings.Join(args[:3], " "), func(t *testing.T) {
			srv, api := newFakeAPI(t, map[string]func(recordedRequest) fakeReply{
				"GET " + depFeaturePath: reply(http.StatusOK, depListReply(false)),
			})
			f, out := testFactory(srv)
			root := &cobra.Command{Use: "zensu", SilenceErrors: true, SilenceUsage: true}
			root.AddCommand(NewDependenciesCmd(f))
			var stderr bytes.Buffer
			root.SetErr(&stderr)
			if err := runCmd(t, root, args...); err != nil {
				t.Fatalf("dependencies list error: %v", err)
			}
			api.only(t, http.MethodGet, depFeaturePath)
			want := []string{
				"DIRECTION KIND FEATURE TITLE STATUS BLOCKING SOURCE ID NOTE",
				"depends on requires ZEN-7 Session store in-progress yes manual " + depID + " needs the token table and the session cookie",
				"required by uses ZEN-19 Checkout planned (archived) no ghost_scan " + depOtherID,
			}
			if got := depTableLines(out.String()); !slices.Equal(got, want) {
				t.Errorf("table:\n%s\nwant one row per dependency of both directions:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
			lines := strings.Split(out.String(), "\n")
			if strings.Index(lines[0], "KIND") != strings.Index(lines[1], "requires") || strings.Index(lines[0], "ID") != strings.Index(lines[2], depOtherID) {
				t.Errorf("the columns are not aligned:\n%s", out.String())
			}
			if stderr.Len() != 0 {
				t.Errorf("a complete list must print nothing on stderr, got %q", stderr.String())
			}
		})
	}
}

func TestDependenciesList_ResolvesAKeyReference(t *testing.T) {
	srv, api := newFakeAPI(t, map[string]func(recordedRequest) fakeReply{
		"GET " + depResolvePath: depResolve(map[string]string{"ZEN-12": depFeature}),
		"GET " + depFeaturePath: reply(http.StatusOK, depListReply(false)),
	})
	f, out := testFactory(srv)
	if err := runCmd(t, NewDependenciesCmd(f), "list", "zen-12"); err != nil {
		t.Fatalf("dependencies list error: %v", err)
	}
	if refs := depResolvedRefs(api); !slices.Equal(refs, []string{"ZEN-12"}) {
		t.Errorf("resolved %q, want the canonical key ZEN-12 once", refs)
	}
	api.only(t, http.MethodGet, depFeaturePath)
	if !strings.Contains(out.String(), "ZEN-7") {
		t.Errorf("the table of the resolved feature is missing:\n%s", out.String())
	}
}

func TestDependenciesList_SaysWhenTheServerCutTheListOff(t *testing.T) {
	for _, tc := range []struct {
		name       string
		args       []string
		oneStream  bool
		wantStderr string
	}{
		{name: "the table is followed by one warning on stderr", args: []string{"list", depFeature}, wantStderr: depTruncationWarning},
		{name: "the warning follows the table in one stream", args: []string{"list", depFeature}, oneStream: true, wantStderr: depTruncationWarning},
		{name: "--json keeps the truncated field and prints no warning", args: []string{"list", depFeature, "--json"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, _ := newFakeAPI(t, map[string]func(recordedRequest) fakeReply{
				"GET " + depFeaturePath: reply(http.StatusOK, depListReply(true)),
			})
			f, out := testFactory(srv)
			cmd := NewDependenciesCmd(f)
			var stderr bytes.Buffer
			cmd.SetErr(&stderr)
			if tc.oneStream {
				cmd.SetErr(out)
			}
			if err := runCmd(t, cmd, tc.args...); err != nil {
				t.Fatalf("dependencies list error: %v", err)
			}
			if tc.oneStream {
				table, warning, found := strings.Cut(out.String(), "warning: ")
				if !found || "warning: "+warning != depTruncationWarning || len(depTableLines(table)) != 3 {
					t.Errorf("one stream:\n%q\nwant the three table lines first, then the warning", out.String())
				}
				return
			}
			if stderr.String() != tc.wantStderr {
				t.Errorf("stderr:\n%q\nwant:\n%q", stderr.String(), tc.wantStderr)
			}
			if !slices.Contains(tc.args, "--json") {
				if got := depTableLines(out.String()); len(got) != 3 {
					t.Errorf("the rows the server did return must still be printed, got:\n%s", out.String())
				}
				return
			}
			var got any
			if err := json.Unmarshal(out.Bytes(), &got); err != nil {
				t.Fatalf("--json output is not JSON: %v\n%s", err, out.String())
			}
			if a, b := jsonOf(t, got), jsonOf(t, depListReply(true)); a != b {
				t.Errorf("--json output:\n%s\nwant the server's response unchanged:\n%s", a, b)
			}
		})
	}
}

func TestDependenciesList_PrintsEveryDependencyOfAProduct(t *testing.T) {
	rows := []map[string]any{
		depEdgeWith(depEdge(depID, depFeature, depPrerequisite, "requires", true, "needs the token table", "manual"), map[string]map[string]any{
			"dependent":    depFeatureView(depFeature, "ZEN-12", "Login", "planned", "active"),
			"prerequisite": depFeatureView(depPrerequisite, "ZEN-7", "Session store", "in-progress", "active"),
		}),
		depEdgeWith(depEdge(depOtherID, depDependent, depFeature, "uses", false, nil, "ghost_scan"), map[string]map[string]any{
			"dependent":    depFeatureView(depDependent, "ZEN-19", "Checkout", "planned", "active"),
			"prerequisite": depFeatureView(depFeature, "ZEN-12", "Login", "released", "deprecated"),
		}),
	}
	srv := newPagedServer(t, depProductPath, backendPages(rows, 100))
	f, out := testFactory(srv.Server)
	if err := runCmd(t, NewDependenciesCmd(f), "list", "--product", depProduct); err != nil {
		t.Fatalf("dependencies list --product error: %v", err)
	}
	want := []string{
		"DEPENDENT KIND PREREQUISITE PREREQUISITE STATUS BLOCKING SOURCE ID NOTE",
		"ZEN-12 Login requires ZEN-7 Session store in-progress yes manual " + depID + " needs the token table",
		"ZEN-19 Checkout uses ZEN-12 Login released (deprecated) no ghost_scan " + depOtherID,
	}
	if got := depTableLines(out.String()); !slices.Equal(got, want) {
		t.Errorf("table:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	assertPages(t, srv, []int{1})
}

func TestDependenciesList_KeepsServerTextOffTheTerminalControls(t *testing.T) {
	escape, override := string(rune(0x1b)), string(rune(0x202e))
	hostile := depFeatureView(depPrerequisite, "ZEN-7"+escape+"[31m", "Session"+override+" store", "in-progress"+escape+"[0m", "active")
	body := map[string]any{
		"depends_on": []map[string]any{
			depEdgeWith(depEdge(depID, depFeature, depPrerequisite, "requires"+escape+"[2J", true, "line one\r\nline\ttwo"+override, "manual"),
				map[string]map[string]any{"feature": hostile}),
		},
		"required_by": []map[string]any{},
		"truncated":   false,
	}
	srv, _ := newFakeAPI(t, map[string]func(recordedRequest) fakeReply{
		"GET " + depFeaturePath: reply(http.StatusOK, body),
	})
	f, out := testFactory(srv)
	if err := runCmd(t, NewDependenciesCmd(f), "list", depFeature); err != nil {
		t.Fatalf("dependencies list error: %v", err)
	}
	for _, r := range out.String() {
		if r != '\n' && isUnsafeControl(r) {
			t.Fatalf("the table carries the control character %U:\n%q", r, out.String())
		}
	}
	want := "depends on requires[2J ZEN-7[31m Session store in-progress[0m yes manual " + depID + " line one line two"
	if got := depTableLines(out.String()); len(got) != 2 || got[1] != want {
		t.Errorf("row:\n%q\nwant the text without its control characters, the note on one line:\n%q", got, want)
	}
}

func TestDependenciesOutput_KeepsServerTextOffTheTerminalControls(t *testing.T) {
	escape, override := string(rune(0x1b)), string(rune(0x202e))
	hostileID, cleanID := depID+escape+"[5m", depID+"[5m"
	kind, source := "requires"+escape+"[2J\r\n", "manual"+escape+"[1m"
	note := "line one\r\nline\ttwo" + override
	dependent := depFeatureView(depFeature, "ZEN-12"+escape+"[31m", "Log"+override+"in", "planned", "active")
	prerequisite := depFeatureView(depPrerequisite, "ZEN-7"+escape+"[31m", "Session\tstore"+override, "in-progress\r\n", "deprecated"+escape+"[0m")
	written := depEdgeWith(depEdge(hostileID, depFeature, depPrerequisite, kind, true, note, source),
		map[string]map[string]any{"feature": prerequisite})
	listed := depEdgeWith(depEdge(hostileID, depFeature, depPrerequisite, kind, true, note, source),
		map[string]map[string]any{"dependent": dependent, "prerequisite": prerequisite})
	for _, tc := range []struct {
		name   string
		route  string
		status int
		reply  any
		args   []string
		want   string
		rows   []string
	}{
		{
			name:   "add",
			route:  "POST " + depFeaturePath,
			status: http.StatusCreated,
			reply:  written,
			args:   []string{"add", depFeature, "--on", depPrerequisite},
			want:   "Added dependency " + cleanID + ": " + depFeature + " requires[2J ZEN-7[31m Session store (in-progress (deprecated[0m), blocking)\n",
		},
		{
			name:   "update",
			route:  "PATCH " + depItemPath,
			status: http.StatusOK,
			reply:  written,
			args:   []string{"update", depFeature, depID, "--kind", "requires"},
			want:   "Updated dependency " + depID + ": requires[2J, blocking\n",
		},
		{
			name:   "list --product",
			route:  "GET " + depProductPath,
			status: http.StatusOK,
			reply:  map[string]any{"data": []map[string]any{listed}, "total": 1, "page": 1, "perPage": 100},
			args:   []string{"list", "--product", depProduct},
			rows: []string{
				"DEPENDENT KIND PREREQUISITE PREREQUISITE STATUS BLOCKING SOURCE ID NOTE",
				"ZEN-12[31m Login requires[2J ZEN-7[31m Session store in-progress (deprecated[0m) yes manual[1m " + cleanID + " line one line two",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, _ := newFakeAPI(t, map[string]func(recordedRequest) fakeReply{tc.route: reply(tc.status, tc.reply)})
			f, out := testFactory(srv)
			if err := runCmd(t, NewDependenciesCmd(f), tc.args...); err != nil {
				t.Fatalf("dependencies %s error: %v", tc.name, err)
			}
			for _, r := range out.String() {
				if r != '\n' && isUnsafeControl(r) {
					t.Fatalf("stdout carries the control character %U:\n%q", r, out.String())
				}
			}
			if tc.rows != nil {
				if got := depTableLines(out.String()); !slices.Equal(got, tc.rows) {
					t.Errorf("table:\n%q\nwant the text without its control characters, one row per dependency:\n%q", got, tc.rows)
				}
				return
			}
			if out.String() != tc.want {
				t.Errorf("stdout = %q\nwant the text without its control characters on one line:\n%q", out.String(), tc.want)
			}
		})
	}
}

func TestDependenciesList_ReturnsAWriteErrorWithoutTheWarning(t *testing.T) {
	broken := errors.New("broken pipe")
	srv, _ := newFakeAPI(t, map[string]func(recordedRequest) fakeReply{
		"GET " + depFeaturePath: reply(http.StatusOK, depListReply(true)),
	})
	f, _ := testFactory(srv)
	f.Out = failingWriter{err: broken}
	cmd := NewDependenciesCmd(f)
	var stderr bytes.Buffer
	cmd.SetErr(&stderr)
	if err := runCmd(t, cmd, "list", depFeature); !errors.Is(err, broken) {
		t.Fatalf("err = %v, want the write error of the table", err)
	}
	if strings.Contains(stderr.String(), "warning:") {
		t.Errorf("no warning may follow a table that could not be written, got %q", stderr.String())
	}
}

func TestDependencies_RefuseBadInputBeforeAnyRequest(t *testing.T) {
	twice := "the feature is given twice; pass it as an argument or with --feature, not both"
	target := "pass the feature and the dependency id; the feature also goes with --feature"
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"list"}, "pass a feature, as an argument or with --feature, or --product"},
		{[]string{"list", depFeature, "--product", depProduct}, "pass a feature or --product, not both"},
		{[]string{"list", "--feature", depFeature, depPrerequisite}, twice},
		{[]string{"list", "login-form"}, `--feature must be a KEY-N reference or a UUID, got "login-form"`},
		{[]string{"list", "--product", "p1"}, `--product must be a UUID, got "p1"`},
		{[]string{"list", depFeature, depPrerequisite}, "accepts at most 1 arg(s), received 2"},
		{[]string{"add", "--on", depPrerequisite}, "pass the dependent feature, as an argument or with --feature"},
		{[]string{"add", depFeature}, "--on is required"},
		{[]string{"add", "ZEN-12", "--on", "../" + depPrerequisite}, `--on must be a KEY-N reference or a UUID, got "../` + depPrerequisite + `"`},
		{[]string{"add", "login form", "--on", depPrerequisite}, `--feature must be a KEY-N reference or a UUID, got "login form"`},
		{[]string{"add", "--feature", depFeature, depDependent, "--on", depPrerequisite}, twice},
		{[]string{"add", depFeature, "--on", depPrerequisite, "--note", "a", "--note-file", "-"}, "if any flags in the group [note note-file] are set none of the others can be; [note note-file] were all set"},
		{[]string{"update"}, "accepts between 1 and 2 arg(s), received 0"},
		{[]string{"update", depID, "--kind", "uses"}, target},
		{[]string{"update", depFeature, "d1", "--kind", "uses"}, `the dependency id must be a UUID, got "d1"`},
		{[]string{"update", "ZEN-12", depID}, "nothing to update: pass --kind, --note or --note-file"},
		{[]string{"update", "--feature", depFeature, depDependent, depID, "--kind", "uses"}, twice},
		{[]string{"update", "nope", depID, "--kind", "uses"}, `--feature must be a KEY-N reference or a UUID, got "nope"`},
		{[]string{"remove", depID}, target},
		{[]string{"remove", depFeature, "../" + depID}, `the dependency id must be a UUID, got "../` + depID + `"`},
		{[]string{"remove", "--feature", depFeature, depDependent, depID}, twice},
		{[]string{"remove", depFeature, depID, "--json"}, "unknown flag: --json"},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			srv, api := newFakeAPI(t, map[string]func(recordedRequest) fakeReply{})
			f, out := testFactory(srv)
			cmd := NewDependenciesCmd(f)
			cmd.SetErr(&bytes.Buffer{})
			err := runCmd(t, cmd, tc.args...)
			if err == nil || err.Error() != tc.want {
				t.Fatalf("err = %v\nwant  %s", err, tc.want)
			}
			if calls := api.summary(); len(calls) != 0 {
				t.Errorf("bad input must fail before any request, got %v", calls)
			}
			if out.Len() != 0 {
				t.Errorf("bad input must print nothing on stdout, got %q", out.String())
			}
		})
	}
}

func TestDependencies_ReportUnexpectedResponses(t *testing.T) {
	for _, tc := range []struct {
		name   string
		args   []string
		routes map[string]func(recordedRequest) fakeReply
		want   string
		prefix bool
	}{
		{
			name:   "a reference the server resolves to nothing",
			args:   []string{"list", "ZEN-12"},
			routes: map[string]func(recordedRequest) fakeReply{"GET " + depResolvePath: reply(http.StatusOK, `{}`)},
			want:   "resolve ZEN-12: unexpected response",
		},
		{
			name:   "a reference the server resolves to something that is no feature id",
			args:   []string{"list", "ZEN-12"},
			routes: map[string]func(recordedRequest) fakeReply{"GET " + depResolvePath: reply(http.StatusOK, `{"id":"../products"}`)},
			want:   "resolve ZEN-12: unexpected response",
		},
		{
			name:   "an unknown reference keeps the server's refusal",
			args:   []string{"list", "ZEN-99"},
			routes: map[string]func(recordedRequest) fakeReply{"GET " + depResolvePath: depResolve(nil)},
			want:   "resolve ZEN-99: feature not found (status 404, code not_found)",
		},
		{
			name:   "add sends nothing when the dependent's reference is unknown",
			args:   []string{"add", "ZEN-99", "--on", depPrerequisite},
			routes: map[string]func(recordedRequest) fakeReply{"GET " + depResolvePath: depResolve(nil)},
			want:   "resolve ZEN-99: feature not found (status 404, code not_found)",
		},
		{
			name:   "add sends nothing when the prerequisite's reference is unknown",
			args:   []string{"add", depFeature, "--on", "ZEN-99"},
			routes: map[string]func(recordedRequest) fakeReply{"GET " + depResolvePath: depResolve(nil)},
			want:   "resolve ZEN-99: feature not found (status 404, code not_found)",
		},
		{
			name:   "update sends nothing when the feature's reference is unknown",
			args:   []string{"update", "ZEN-99", depID, "--kind", "uses"},
			routes: map[string]func(recordedRequest) fakeReply{"GET " + depResolvePath: depResolve(nil)},
			want:   "resolve ZEN-99: feature not found (status 404, code not_found)",
		},
		{
			name:   "remove sends nothing when the feature's reference is unknown",
			args:   []string{"remove", "ZEN-99", depID},
			routes: map[string]func(recordedRequest) fakeReply{"GET " + depResolvePath: depResolve(nil)},
			want:   "resolve ZEN-99: feature not found (status 404, code not_found)",
		},
		{
			name:   "a feature's dependencies that are no object",
			args:   []string{"list", depFeature},
			routes: map[string]func(recordedRequest) fakeReply{"GET " + depFeaturePath: reply(http.StatusOK, `[]`)},
			want:   "unexpected dependencies response: json: cannot unmarshal array",
			prefix: true,
		},
		{
			name:   "a product's dependencies that are no list",
			args:   []string{"list", "--product", depProduct},
			routes: map[string]func(recordedRequest) fakeReply{"GET " + depProductPath: reply(http.StatusOK, `{"data":"none","total":1}`)},
			want:   "unexpected dependencies response: json: cannot unmarshal string",
			prefix: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, _ := newFakeAPI(t, tc.routes)
			f, out := testFactory(srv)
			cmd := NewDependenciesCmd(f)
			cmd.SetErr(&bytes.Buffer{})
			err := runCmd(t, cmd, tc.args...)
			if err == nil || (err.Error() != tc.want && !(tc.prefix && strings.HasPrefix(err.Error(), tc.want))) {
				t.Fatalf("err = %v\nwant  %s", err, tc.want)
			}
			if out.Len() != 0 {
				t.Errorf("an unexpected response must print nothing on stdout, got %q", out.String())
			}
		})
	}
}

func TestDependenciesAdd_SendsTheDependencyAndNamesIt(t *testing.T) {
	note := "The login form reads the session cookie; it's set by `ZEN-7`.\n"
	for _, tc := range []struct {
		name         string
		args         []string
		noteFromFile bool
		reply        any
		wantBody     map[string]any
		wantResolved []string
		wantOut      string
	}{
		{
			name:         "KEY-N references, a kind and a note from a file",
			args:         []string{"add", "zen-12", "--on", "ZEN-7", "--kind", "uses"},
			noteFromFile: true,
			reply:        depCreatedRow("uses", false, strings.TrimSuffix(note, "\n")),
			wantBody:     map[string]any{"dependsOnFeatureId": depPrerequisite, "kind": "uses", "note": strings.TrimSuffix(note, "\n")},
			wantResolved: []string{"ZEN-12", "ZEN-7"},
			wantOut:      "Added dependency " + depID + ": ZEN-12 uses ZEN-7 Session store (in-progress)\n",
		},
		{
			name:     "UUIDs without a kind or a note send only the prerequisite",
			args:     []string{"add", "--feature", depFeature, "--on", depPrerequisite},
			reply:    depCreatedRow("requires", true, nil),
			wantBody: map[string]any{"dependsOnFeatureId": depPrerequisite},
			wantOut:  "Added dependency " + depID + ": " + depFeature + " requires ZEN-7 Session store (in-progress, blocking)\n",
		},
		{
			name:     "an inline note travels as given",
			args:     []string{"add", depFeature, "--on", depPrerequisite, "--note", "shared session"},
			reply:    depCreatedRow("requires", false, "shared session"),
			wantBody: map[string]any{"dependsOnFeatureId": depPrerequisite, "note": "shared session"},
			wantOut:  "Added dependency " + depID + ": " + depFeature + " requires ZEN-7 Session store (in-progress)\n",
		},
		{
			name:     "an answer without the row still confirms what was asked",
			args:     []string{"add", depFeature, "--on", depPrerequisite},
			reply:    `{}`,
			wantBody: map[string]any{"dependsOnFeatureId": depPrerequisite},
			wantOut:  "Added dependency: " + depFeature + " depends on " + depPrerequisite + "\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, api := newFakeAPI(t, map[string]func(recordedRequest) fakeReply{
				"GET " + depResolvePath:  depResolve(map[string]string{"ZEN-12": depFeature, "ZEN-7": depPrerequisite}),
				"POST " + depFeaturePath: reply(http.StatusCreated, tc.reply),
			})
			f, out := testFactory(srv)
			args := slices.Clone(tc.args)
			if tc.noteFromFile {
				args = append(args, "--note-file", writeValueFile(t, note))
			}
			if err := runCmd(t, NewDependenciesCmd(f), args...); err != nil {
				t.Fatalf("dependencies add error: %v", err)
			}
			if got := api.only(t, http.MethodPost, depFeaturePath); jsonOf(t, got.Body) != jsonOf(t, tc.wantBody) {
				t.Errorf("request body = %s, want exactly %s", got.Raw, jsonOf(t, tc.wantBody))
			}
			if refs := depResolvedRefs(api); !slices.Equal(refs, tc.wantResolved) {
				t.Errorf("resolved %q, want %q", refs, tc.wantResolved)
			}
			if out.String() != tc.wantOut {
				t.Errorf("stdout = %q\nwant     %q", out.String(), tc.wantOut)
			}
		})
	}
}

func TestDependenciesWrites_PrintTheResponseWithJSON(t *testing.T) {
	row := depCreatedRow("uses", false, "shared session")
	for _, tc := range []struct {
		name  string
		route string
		args  []string
	}{
		{"add", "POST " + depFeaturePath, []string{"add", depFeature, "--on", depPrerequisite, "--json"}},
		{"update", "PATCH " + depItemPath, []string{"update", depFeature, depID, "--kind", "uses", "--json"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, _ := newFakeAPI(t, map[string]func(recordedRequest) fakeReply{tc.route: reply(http.StatusOK, row)})
			f, out := testFactory(srv)
			if err := runCmd(t, NewDependenciesCmd(f), tc.args...); err != nil {
				t.Fatalf("dependencies %s --json error: %v", tc.name, err)
			}
			var got any
			if err := json.Unmarshal(out.Bytes(), &got); err != nil {
				t.Fatalf("--json output is not JSON: %v\n%s", err, out.String())
			}
			if a, b := jsonOf(t, got), jsonOf(t, row); a != b {
				t.Errorf("--json output:\n%s\nwant the server's row unchanged:\n%s", a, b)
			}
		})
	}
}

func TestDependenciesUpdate_SendsOnlyTheGivenFields(t *testing.T) {
	for _, tc := range []struct {
		name         string
		args         []string
		stdin        string
		reply        any
		wantBody     string
		wantResolved []string
		wantOut      string
	}{
		{
			name:     "a new kind",
			args:     []string{"update", depFeature, depID, "--kind", "requires"},
			reply:    depCreatedRow("requires", true, nil),
			wantBody: `{"kind":"requires"}`,
			wantOut:  "Updated dependency " + depID + ": requires, blocking\n",
		},
		{
			name:     "an empty note clears it",
			args:     []string{"update", "--feature", depFeature, depID, "--note", ""},
			reply:    depCreatedRow("uses", false, nil),
			wantBody: `{"note":""}`,
			wantOut:  "Updated dependency " + depID + ": uses\n",
		},
		{
			name:         "a kind and a note from stdin through the prerequisite's reference",
			args:         []string{"update", "zen-7", depID, "--kind", "uses", "--note-file", "-"},
			stdin:        "optional since the cache landed\n",
			reply:        depCreatedRow("uses", false, "optional since the cache landed"),
			wantBody:     `{"kind":"uses","note":"optional since the cache landed"}`,
			wantResolved: []string{"ZEN-7"},
			wantOut:      "Updated dependency " + depID + ": uses\n",
		},
		{
			name:     "an answer without the row still confirms the dependency",
			args:     []string{"update", depFeature, depID, "--kind", "uses"},
			reply:    `{}`,
			wantBody: `{"kind":"uses"}`,
			wantOut:  "Updated dependency " + depID + "\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, api := newFakeAPI(t, map[string]func(recordedRequest) fakeReply{
				"GET " + depResolvePath: depResolve(map[string]string{"ZEN-7": depFeature}),
				"PATCH " + depItemPath:  reply(http.StatusOK, tc.reply),
			})
			f, out := testFactory(srv)
			cmd := NewDependenciesCmd(f)
			cmd.SetIn(strings.NewReader(tc.stdin))
			if err := runCmd(t, cmd, tc.args...); err != nil {
				t.Fatalf("dependencies update error: %v", err)
			}
			if got := api.only(t, http.MethodPatch, depItemPath); got.Raw != tc.wantBody {
				t.Errorf("request body = %s, want exactly %s", got.Raw, tc.wantBody)
			}
			if refs := depResolvedRefs(api); !slices.Equal(refs, tc.wantResolved) {
				t.Errorf("resolved %q, want %q", refs, tc.wantResolved)
			}
			if out.String() != tc.wantOut {
				t.Errorf("stdout = %q\nwant     %q", out.String(), tc.wantOut)
			}
		})
	}
}

func TestDependenciesRemove_DeletesTheDependency(t *testing.T) {
	for _, args := range [][]string{
		{"remove", depFeature, depID},
		{"remove", "--feature", "ZEN-7", depID},
	} {
		t.Run(strings.Join(args[:2], " "), func(t *testing.T) {
			srv, api := newFakeAPI(t, map[string]func(recordedRequest) fakeReply{
				"GET " + depResolvePath: depResolve(map[string]string{"ZEN-7": depFeature}),
				"DELETE " + depItemPath: reply(http.StatusNoContent, nil),
			})
			f, out := testFactory(srv)
			if err := runCmd(t, NewDependenciesCmd(f), args...); err != nil {
				t.Fatalf("dependencies remove error: %v", err)
			}
			if got := api.only(t, http.MethodDelete, depItemPath); got.Raw != "" {
				t.Errorf("a removal sends no body, got %q", got.Raw)
			}
			if want := "Removed dependency " + depID + "\n"; out.String() != want {
				t.Errorf("stdout = %q, want %q", out.String(), want)
			}
		})
	}
}

func TestDependencies_PrintServerRefusalsWithTheirCode(t *testing.T) {
	escape, override := string(rune(0x1b)), string(rune(0x202e))
	cyclePath := []map[string]any{
		{"id": depPrerequisite, "ref": "ZEN-7", "slug": "zen-7", "title": "Session store"},
		{"id": depDependent, "ref": "ZEN-9", "slug": "zen-9", "title": "Token service"},
		{"id": depFeature, "ref": "ZEN-12", "slug": "zen-12", "title": "Login"},
	}
	cycle := func(message string, path any) string {
		return jsonOf(t, map[string]any{"code": "dependency_cycle", "message": message, "path": path})
	}
	add := []string{"add", depFeature, "--on", depPrerequisite}
	update := []string{"update", depFeature, depID, "--kind", "requires"}
	remove := []string{"remove", depFeature, depID}
	for _, tc := range []struct {
		name   string
		args   []string
		status int
		body   string
		json   bool
		want   string
	}{
		{
			name: "add: the dependency exists", args: add, status: http.StatusConflict,
			body: `{"code":"dependency_exists","message":"this feature already depends on that feature"}`,
			want: "error: this feature already depends on that feature (status 409, code dependency_exists)\n",
		},
		{
			name: "add: the dependency exists, with --json", args: add, status: http.StatusConflict, json: true,
			body: `{"code":"dependency_exists","message":"this feature already depends on that feature"}`,
			want: "error: this feature already depends on that feature (status 409, code dependency_exists)\n" +
				`{"error":{"status":409,"code":"dependency_exists","message":"this feature already depends on that feature"}}` + "\n",
		},
		{
			name: "add: the limit per direction is reached", args: add, status: http.StatusConflict,
			body: `{"code":"dependency_limit_reached","message":"this feature already depends on 500 features, the most a feature can depend on"}`,
			want: "error: this feature already depends on 500 features, the most a feature can depend on (status 409, code dependency_limit_reached)\n",
		},
		{
			name: "add: the prerequisite is not found", args: add, status: http.StatusNotFound,
			body: `{"code":"dependency_prerequisite_not_found","message":"the feature to depend on was not found"}`,
			want: "error: the feature to depend on was not found (status 404, code dependency_prerequisite_not_found)\n",
		},
		{
			name: "add: the feature itself", args: add, status: http.StatusBadRequest,
			body: `{"code":"dependency_self","message":"a feature cannot depend on itself"}`,
			want: "error: a feature cannot depend on itself (status 400, code dependency_self)\n",
		},
		{
			name: "add: a feature and its sub-feature", args: add, status: http.StatusBadRequest,
			body: `{"code":"dependency_parent_child","message":"a feature and its own sub-feature cannot depend on each other"}`,
			want: "error: a feature and its own sub-feature cannot depend on each other (status 400, code dependency_parent_child)\n",
		},
		{
			name: "add: a feature of another product", args: add, status: http.StatusBadRequest,
			body: `{"code":"dependency_cross_product","message":"a feature can only depend on a feature of the same product"}`,
			want: "error: a feature can only depend on a feature of the same product (status 400, code dependency_cross_product)\n",
		},
		{
			name: "add: an unknown kind", args: append(slices.Clone(add), "--kind", "needs"), status: http.StatusBadRequest,
			body: `{"code":"dependency_kind_invalid","message":"kind must be 'requires' or 'uses'"}`,
			want: "error: kind must be 'requires' or 'uses' (status 400, code dependency_kind_invalid)\n",
		},
		{
			name: "add: a note that is too long", args: append(slices.Clone(add), "--note", strings.Repeat("n", 2001)), status: http.StatusBadRequest,
			body: `{"code":"dependency_note_invalid","message":"note must be at most 2000 characters"}`,
			want: "error: note must be at most 2000 characters (status 400, code dependency_note_invalid)\n",
		},
		{
			name: "add: a cycle is named from the path", args: add, status: http.StatusConflict,
			body: cycle(depCycleMessage, cyclePath),
			want: "error: " + depCycleMessage + " (status 409, code dependency_cycle)\n",
		},
		{
			name: "add: a cycle is named from the path whatever the message says", args: add, status: http.StatusConflict, json: true,
			body: cycle("dependency cycle", cyclePath),
			want: "error: " + depCycleMessage + " (status 409, code dependency_cycle)\n" +
				`{"error":{"status":409,"code":"dependency_cycle","message":"` + depCycleMessage + `"}}` + "\n",
		},
		{
			name: "update: a cycle is named from the path", args: update, status: http.StatusConflict,
			body: cycle("dependency cycle", cyclePath),
			want: "error: " + depCycleMessage + " (status 409, code dependency_cycle)\n",
		},
		{
			name: "add: a cycle path keeps terminal controls out", args: add, status: http.StatusConflict,
			body: cycle("dependency cycle", []map[string]any{{"ref": "ZEN-7" + escape + "[31m"}, {"ref": override + "ZEN-9"}}),
			want: "error: this dependency would close a cycle of requires dependencies: ZEN-7[31m requires ZEN-9 requires ZEN-7[31m (status 409, code dependency_cycle)\n",
		},
		{
			name: "add: a cycle without a path keeps the server's message", args: add, status: http.StatusConflict,
			body: `{"code":"dependency_cycle","message":"dependency cycle"}`,
			want: "error: dependency cycle (status 409, code dependency_cycle)\n",
		},
		{
			name: "add: a cycle with an unnamed step keeps the server's message", args: add, status: http.StatusConflict,
			body: cycle("dependency cycle", []map[string]any{{"ref": "ZEN-7"}, {"ref": " "}}),
			want: "error: dependency cycle (status 409, code dependency_cycle)\n",
		},
		{
			name: "add: a cycle whose path is no list keeps the server's message", args: add, status: http.StatusConflict,
			body: cycle("dependency cycle", "ZEN-7"),
			want: "error: dependency cycle (status 409, code dependency_cycle)\n",
		},
		{
			name: "update: the dependency is not this feature's", args: update, status: http.StatusNotFound,
			body: `{"code":"not_found","message":"dependency not found for this feature"}`,
			want: "error: dependency not found for this feature (status 404, code not_found)\n",
		},
		{
			name: "remove: the dependency is not this feature's", args: remove, status: http.StatusNotFound,
			body: `{"code":"not_found","message":"dependency not found for this feature"}`,
			want: "error: dependency not found for this feature (status 404, code not_found)\n",
		},
		{
			name: "list: the feature is not found, with --json", args: []string{"list", depFeature}, status: http.StatusNotFound, json: true,
			body: `{"code":"not_found","message":"feature not found"}`,
			want: "error: feature not found (status 404, code not_found)\n" + `{"error":{"status":404,"code":"not_found","message":"feature not found"}}` + "\n",
		},
		{
			name: "list: a product the key may not read", args: []string{"list", "--product", depProduct}, status: http.StatusForbidden,
			body: `{"code":"forbidden","message":"insufficient scope"}`,
			want: "error: insufficient scope (status 403, code forbidden)\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			refuse := reply(tc.status, tc.body)
			srv, api := newFakeAPI(t, map[string]func(recordedRequest) fakeReply{
				"GET " + depFeaturePath:  refuse,
				"POST " + depFeaturePath: refuse,
				"GET " + depProductPath:  refuse,
				"PATCH " + depItemPath:   refuse,
				"DELETE " + depItemPath:  refuse,
			})
			f, out := testFactory(srv)
			args := slices.Clone(tc.args)
			if tc.json {
				args = append(args, "--json")
			}
			if got := depErrorOutput(t, f, args...); got != tc.want {
				t.Fatalf("stderr = %q\nwant     %q", got, tc.want)
			}
			if tc.json {
				assertJSONErrorIsTheLastLine(t, tc.want)
			}
			if out.Len() != 0 {
				t.Errorf("a refused command must print nothing on stdout, got %q", out.String())
			}
			if calls := api.summary(); len(calls) != 1 {
				t.Errorf("a refused command must not retry, got %v", calls)
			}
		})
	}
}

func TestDependenciesHelp_NamesKindsDirectionsAndRefusals(t *testing.T) {
	group := NewDependenciesCmd(&Factory{})
	if !slices.Equal(group.Aliases, []string{"deps"}) {
		t.Errorf("aliases = %q, want deps", group.Aliases)
	}
	for sub, wants := range map[string][]string{
		"list": {
			`in a "depends on" row the listed feature blocks this one, in a "required by" row this feature blocks the listed one`,
			`a "warning: <message>" line on stderr says so`,
			"--json keeps the response's truncated field",
			"With --product instead of a feature, list every dependency of the product",
		},
		"add": {
			"The feature named first is the dependent, --on names the prerequisite.",
			"dependency_exists", "dependency_self", "dependency_parent_child", "dependency_cross_product",
			"dependency_prerequisite_not_found", "dependency_limit_reached", "dependency_cycle",
			"A uses dependency may close a cycle.",
		},
		"update": {"only the given flags change", "the dependent or the prerequisite", "dependency_cycle"},
		"remove": {"the dependent or the prerequisite", "a dependency of an archived feature can be removed too"},
	} {
		cmd := findChild(group, sub)
		if cmd == nil {
			t.Errorf("dependencies has no %s command", sub)
			continue
		}
		for _, want := range wants {
			if !strings.Contains(cmd.Long, want) {
				t.Errorf("dependencies %s help must say %q, got:\n%s", sub, want, cmd.Long)
			}
		}
		if sub != "remove" && !strings.Contains(cmd.Long, dependenciesHelp) {
			t.Errorf("dependencies %s help must explain kinds and blocking, got:\n%s", sub, cmd.Long)
		}
	}
}
