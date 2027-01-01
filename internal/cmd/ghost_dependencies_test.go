package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const (
	ghostScan           = "77777777-7777-4777-8777-777777777777"
	ghostScansRoute     = "/api/products/" + depProduct + "/ghost/scans"
	ghostScanRoute      = ghostScansRoute + "/" + ghostScan
	ghostListRoute      = ghostScanRoute + "/dependencies"
	ghostCandidateBatch = ghostScanRoute + "/batch-review"
	ghostEdgeBatch      = ghostListRoute + "/batch-review"
	ghostApplyRoute     = ghostScanRoute + "/apply"

	ghostCandidateID      = "cccccccc-cccc-4ccc-8ccc-cccccccccccc"
	ghostOtherCandidateID = "dddddddd-dddd-4ddd-8ddd-dddddddddddd"

	ghostCandidatesJSON = `[{"slug":"checkout","title":"Checkout"},{"slug":"search","title":"Search"}]`
	ghostEdgesJSON      = `[{"dependentSlug":"checkout","prerequisiteSlug":"payments","kind":"requires","confidenceScore":0.9,"evidence":"src/checkout.go:12"},{"dependentSlug":"search","prerequisiteSlug":"payments"}]`

	ghostDroppedWarning = "warning: this server does not know the dependencies of a ghost scan, so it stored none of the 2 sent; they need Zensu backend v0.136.0 or later\n"
	ghostNoRoute        = "404 page not found\n"
	ghostUnknownEdges   = "this server does not know the dependencies of a ghost scan; they need Zensu backend v0.136.0 or later"
)

type ghostOutcome struct {
	stdout string
	stderr string
	err    error
}

func runGhost(t *testing.T, srv *httptest.Server, args ...string) ghostOutcome {
	t.Helper()
	f, out := testFactory(srv)
	cmd := NewGhostCmd(f)
	cmd.SilenceErrors = true
	var stderr bytes.Buffer
	cmd.SetErr(&stderr)
	cmd.SetArgs(args)
	ran, err := cmd.ExecuteC()
	WriteError(&stderr, ran, args, err)
	return ghostOutcome{stdout: out.String(), stderr: stderr.String(), err: err}
}

func (o ghostOutcome) want(t *testing.T, stdout, stderr string) {
	t.Helper()
	if o.stdout != stdout {
		t.Errorf("stdout:\n%q\nwant:\n%q", o.stdout, stdout)
	}
	if o.stderr != stderr {
		t.Errorf("stderr:\n%q\nwant:\n%q", o.stderr, stderr)
	}
	if failed := strings.HasPrefix(stderr, "error: ") || strings.Contains(stderr, "\nerror: "); failed != (o.err != nil) {
		t.Errorf("error = %v, want a failure: %v", o.err, failed)
	}
}

func sameJSON(t *testing.T, got, want string) bool {
	t.Helper()
	var a, b any
	if err := json.Unmarshal([]byte(got), &a); err != nil {
		t.Fatalf("not one JSON document: %v\n%s", err, got)
	}
	if err := json.Unmarshal([]byte(want), &b); err != nil {
		t.Fatalf("decode the expected JSON: %v\n%s", err, want)
	}
	return reflect.DeepEqual(a, b)
}

func ghostCreated(candidates int, dependencies any, warnings ...string) map[string]any {
	body := map[string]any{
		"scan":              map[string]any{"id": ghostScan, "candidates_total": candidates},
		"warnings":          append([]string{}, warnings...),
		"supersededScanIds": []string{},
	}
	if dependencies != nil {
		body["dependenciesTotal"] = dependencies
	}
	return body
}

func TestGhostScan_SendsDependenciesNextToCandidatesOrAlone(t *testing.T) {
	for _, tc := range []struct {
		name       string
		args       []string
		reply      map[string]any
		wantBody   string
		wantStdout string
	}{
		{
			name:       "candidates and dependencies",
			args:       []string{"--candidates", ghostCandidatesJSON, "--dependencies", ghostEdgesJSON},
			reply:      ghostCreated(2, 2),
			wantBody:   `{"source":"api","candidates":` + ghostCandidatesJSON + `,"dependencies":` + ghostEdgesJSON + `}`,
			wantStdout: "Created ghost scan " + ghostScan + " (2 candidates, 2 dependencies)\n",
		},
		{
			name:       "dependencies alone need no candidates",
			args:       []string{"--dependencies", ghostEdgesJSON},
			reply:      ghostCreated(0, 2),
			wantBody:   `{"source":"api","dependencies":` + ghostEdgesJSON + `}`,
			wantStdout: "Created ghost scan " + ghostScan + " (0 candidates, 2 dependencies)\n",
		},
		{
			name:       "candidates alone send no dependencies",
			args:       []string{"--candidates", ghostCandidatesJSON},
			reply:      ghostCreated(2, 0),
			wantBody:   `{"source":"api","candidates":` + ghostCandidatesJSON + `}`,
			wantStdout: "Created ghost scan " + ghostScan + " (2 candidates, 0 dependencies)\n",
		},
		{
			name:       "an older server counts no dependencies, and nothing is lost when none were sent",
			args:       []string{"--candidates", ghostCandidatesJSON},
			reply:      ghostCreated(2, nil),
			wantBody:   `{"source":"api","candidates":` + ghostCandidatesJSON + `}`,
			wantStdout: "Created ghost scan " + ghostScan + " (2 candidates)\n",
		},
		{
			name:       "an empty dependency list loses nothing on an older server either",
			args:       []string{"--candidates", ghostCandidatesJSON, "--dependencies", "[]"},
			reply:      ghostCreated(2, nil),
			wantBody:   `{"source":"api","candidates":` + ghostCandidatesJSON + `,"dependencies":[]}`,
			wantStdout: "Created ghost scan " + ghostScan + " (2 candidates)\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, api := newFakeAPI(t, map[string]func(recordedRequest) fakeReply{
				"POST " + ghostScansRoute: reply(http.StatusCreated, tc.reply),
			})
			got := runGhost(t, srv, append([]string{"scan", "--product", depProduct}, tc.args...)...)
			got.want(t, tc.wantStdout, "")
			if body := api.only(t, http.MethodPost, ghostScansRoute).Raw; !sameJSON(t, body, tc.wantBody) {
				t.Errorf("request body:\n%s\nwant:\n%s", body, tc.wantBody)
			}
		})
	}
}

func TestGhostScan_RefusesAGivenButEmptyListBeforeAnyRequest(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"empty candidates next to dependencies", []string{"--candidates", "", "--dependencies", ghostEdgesJSON}, "--candidates"},
		{"empty dependencies next to candidates", []string{"--candidates", ghostCandidatesJSON, "--dependencies", ""}, "--dependencies"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, api := newFakeAPI(t, nil)
			runGhost(t, srv, append([]string{"scan", "--product", depProduct}, tc.args...)...).
				want(t, "", "error: "+tc.want+" must be a JSON array: unexpected end of JSON input\n")
			if len(api.calls()) != 0 {
				t.Errorf("sent %v, want no request", api.summary())
			}
		})
	}
}

func TestGhostScan_SaysWhenAnOlderServerDroppedTheDependencies(t *testing.T) {
	const slugWarning = "candidate 'search' matches existing feature slug"
	dropped := ghostCreated(2, nil, slugWarning)
	args := []string{"scan", "--product", depProduct, "--candidates", ghostCandidatesJSON, "--dependencies", ghostEdgesJSON}
	routes := map[string]func(recordedRequest) fakeReply{"POST " + ghostScansRoute: reply(http.StatusCreated, dropped)}

	t.Run("the warning follows the summary and comes before the server's own warnings", func(t *testing.T) {
		srv, _ := newFakeAPI(t, routes)
		runGhost(t, srv, args...).want(t,
			"Created ghost scan "+ghostScan+" (2 candidates)\n",
			ghostDroppedWarning+"warning: "+slugWarning+"\n")
	})

	t.Run("--json prints the response unchanged and the warning still goes to stderr", func(t *testing.T) {
		srv, _ := newFakeAPI(t, routes)
		got := runGhost(t, srv, append(slices.Clone(args), "--json")...)
		got.want(t, got.stdout, ghostDroppedWarning)
		if !sameJSON(t, got.stdout, jsonOf(t, dropped)) {
			t.Errorf("stdout:\n%s\nwant the server's response unchanged:\n%s", got.stdout, jsonOf(t, dropped))
		}
		if strings.Contains(got.stdout, "dependenciesTotal") {
			t.Errorf("the output must not invent a count the server did not send:\n%s", got.stdout)
		}
	})

	t.Run("a failed write of the warning is returned", func(t *testing.T) {
		broken := errors.New("broken pipe")
		srv, _ := newFakeAPI(t, routes)
		f, _ := testFactory(srv)
		cmd := NewGhostCmd(f)
		cmd.SetErr(failingWriter{err: broken})
		if err := runCmd(t, cmd, args...); !errors.Is(err, broken) {
			t.Errorf("error = %v, want the write error", err)
		}
	})
}

func TestGhostScan_ExplainsAnOlderServersRefusalOfDependenciesAlone(t *testing.T) {
	refusal := func(message string) func(recordedRequest) fakeReply {
		return reply(http.StatusBadRequest, map[string]any{"code": "bad_request", "message": message})
	}
	const (
		needsCandidate = "at least one candidate is required"
		unsupported    = "this server takes no ghost scan without candidates, so nothing was stored; a scan of dependencies alone needs Zensu backend v0.136.0 or later"
		unknownSlug    = `dependency 0: prerequisiteSlug "payments" is neither a candidate of this scan nor an active feature of this product`
	)
	for _, tc := range []struct {
		name    string
		args    []string
		message string
		want    string
	}{
		{
			name:    "dependencies alone",
			args:    []string{"--dependencies", ghostEdgesJSON},
			message: needsCandidate,
			want:    "error: " + unsupported + "\n" + `{"error":{"code":"unsupported","message":"` + unsupported + `"}}` + "\n",
		},
		{
			name:    "an empty candidate list next to dependencies",
			args:    []string{"--candidates", "[]", "--dependencies", ghostEdgesJSON},
			message: needsCandidate,
			want:    "error: " + unsupported + "\n" + `{"error":{"code":"unsupported","message":"` + unsupported + `"}}` + "\n",
		},
		{
			name:    "a scan that sent no dependency keeps the server's refusal",
			args:    []string{"--candidates", "[]"},
			message: needsCandidate,
			want:    "error: " + needsCandidate + " (status 400, code bad_request)\n" + `{"error":{"status":400,"code":"bad_request","message":"` + needsCandidate + `"}}` + "\n",
		},
		{
			name:    "another refusal keeps the server's text",
			args:    []string{"--dependencies", ghostEdgesJSON},
			message: unknownSlug,
			want:    "error: " + unknownSlug + " (status 400, code bad_request)\n" + `{"error":{"status":400,"code":"bad_request","message":` + jsonOf(t, unknownSlug) + `}}` + "\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, api := newFakeAPI(t, map[string]func(recordedRequest) fakeReply{"POST " + ghostScansRoute: refusal(tc.message)})
			runGhost(t, srv, append([]string{"scan", "--product", depProduct, "--json"}, tc.args...)...).want(t, "", tc.want)
			api.only(t, http.MethodPost, ghostScansRoute)
		})
	}
}

func ghostEdge(id, dependent, prerequisite, kind string, confidence, evidence, action any, status string) map[string]any {
	return map[string]any{
		"id": id, "organization_id": depFeature, "product_id": depProduct, "ghost_scan_id": ghostScan,
		"dependent_slug": dependent, "prerequisite_slug": prerequisite, "kind": kind,
		"confidence_score": confidence, "evidence": evidence, "review_status": status, "rejection_reason": nil,
		"apply_action": action, "created_dependency_id": nil,
		"created_at": "2027-01-01T10:00:00Z", "updated_at": "2027-01-01T10:00:00Z",
	}
}

const ghostEdgeHeader = "DEPENDENT KIND PREREQUISITE REVIEW STATUS APPLY ACTION CONFIDENCE ID EVIDENCE"

func TestGhostDependencies_PrintsWhatAReviewNeeds(t *testing.T) {
	rows := []map[string]any{
		ghostEdge(depID, "checkout", "payments", "requires", 0.95, "src/checkout.go:12 calls\npayments.Charge", "created", "approved"),
		ghostEdge(depOtherID, "search", "payments", "uses", nil, nil, nil, "pending"),
	}
	srv, api := newFakeAPI(t, map[string]func(recordedRequest) fakeReply{
		"GET " + ghostListRoute: reply(http.StatusOK, pageBody(rows, 2, 1, 100)),
	})
	got := runGhost(t, srv, "dependencies", ghostScan, "--product", depProduct)
	got.want(t, got.stdout, "")
	api.only(t, http.MethodGet, ghostListRoute)
	want := []string{
		ghostEdgeHeader,
		"checkout requires payments approved created 0.95 " + depID + " src/checkout.go:12 calls payments.Charge",
		"search uses payments pending " + depOtherID,
	}
	if lines := depTableLines(got.stdout); !slices.Equal(lines, want) {
		t.Errorf("table:\n%s\nwant one row per dependency in server order:\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
	lines := strings.Split(got.stdout, "\n")
	for column, cell := range map[string]string{"  REVIEW STATUS  ": "  pending  ", "  ID  ": "  " + depOtherID + "  "} {
		if at := strings.Index(lines[0], column); at < 0 || at != strings.Index(lines[2], cell) {
			t.Errorf("%q does not line up with %q, so an empty cell shifted the row:\n%s", column, cell, got.stdout)
		}
	}
}

func TestGhostDependencies_PrintsTheHeaderForAScanWithoutDependencies(t *testing.T) {
	srv, _ := newFakeAPI(t, map[string]func(recordedRequest) fakeReply{
		"GET " + ghostListRoute: reply(http.StatusOK, pageBody(nil, 0, 1, 100)),
	})
	got := runGhost(t, srv, "dependencies", ghostScan, "--product", depProduct)
	got.want(t, got.stdout, "")
	if lines := depTableLines(got.stdout); !slices.Equal(lines, []string{ghostEdgeHeader}) {
		t.Errorf("table:\n%s\nwant the header alone", got.stdout)
	}
}

func TestGhostDependencies_ReportsAnAnswerItCannotRead(t *testing.T) {
	srv, _ := newFakeAPI(t, map[string]func(recordedRequest) fakeReply{"GET " + ghostListRoute: reply(http.StatusOK, "<html>")})
	runGhost(t, srv, "dependencies", ghostScan, "--product", depProduct).
		want(t, "", "error: unexpected ghost dependencies response: invalid character '<' looking for beginning of value\n")
}

func TestGhostDependencies_KeepsServerTextOffTheTerminalControls(t *testing.T) {
	escape, override := string(rune(0x1b)), string(rune(0x202e))
	hostile := ghostEdge(depID+escape+"[5m", "check"+override+"out", "pay\tments"+escape+"[31m", "requires"+escape+"[2J",
		0.5, "line one\r\nline\ttwo"+override, "created"+escape+"[0m", "approved\r\n")
	srv, _ := newFakeAPI(t, map[string]func(recordedRequest) fakeReply{
		"GET " + ghostListRoute: reply(http.StatusOK, pageBody([]map[string]any{hostile}, 1, 1, 100)),
	})
	got := runGhost(t, srv, "dependencies", ghostScan, "--product", depProduct)
	got.want(t, got.stdout, "")
	for _, r := range got.stdout {
		if r != '\n' && isUnsafeControl(r) {
			t.Fatalf("the table carries the control character %U:\n%q", r, got.stdout)
		}
	}
	want := []string{ghostEdgeHeader, "checkout requires[2J pay ments[31m approved created[0m 0.5 " + depID + "[5m line one line two"}
	if lines := depTableLines(got.stdout); !slices.Equal(lines, want) {
		t.Errorf("table:\n%q\nwant the text without its control characters, one row per dependency:\n%q", lines, want)
	}
}

func TestGhostDependencies_RefusesBadInputBeforeAnyRequest(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"no product", []string{"dependencies", ghostScan}, "--product is required"},
		{"a product that is no UUID", []string{"dependencies", ghostScan, "--product", "shop"}, `--product must be a UUID, got "shop"`},
		{"a scan id that is no UUID", []string{"dependencies", "../x", "--product", depProduct}, `the scan id must be a UUID, got "../x"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, api := newFakeAPI(t, nil)
			runGhost(t, srv, tc.args...).want(t, "", "error: "+tc.want+"\n")
			if len(api.calls()) != 0 {
				t.Errorf("sent %v, want no request", api.summary())
			}
		})
	}
}

func TestGhostDependencies_TellsAMissingRouteFromAMissingScan(t *testing.T) {
	notFound := reply(http.StatusNotFound, map[string]any{"code": "not_found", "message": "ghost scan not found"})
	noRoute := reply(http.StatusNotFound, ghostNoRoute)
	for _, tc := range []struct {
		name   string
		routes map[string]func(recordedRequest) fakeReply
		want   string
		calls  []string
	}{
		{
			name: "a readable scan without the route means an older server",
			routes: map[string]func(recordedRequest) fakeReply{
				"GET " + ghostListRoute: noRoute,
				"GET " + ghostScanRoute: reply(http.StatusOK, map[string]any{"id": ghostScan}),
			},
			want:  "error: " + ghostUnknownEdges + "\n" + `{"error":{"code":"unsupported","message":"` + ghostUnknownEdges + `"}}` + "\n",
			calls: []string{"GET " + ghostListRoute, "GET " + ghostScanRoute},
		},
		{
			name:   "a missing scan keeps the server's refusal and needs no second request",
			routes: map[string]func(recordedRequest) fakeReply{"GET " + ghostListRoute: notFound},
			want:   "error: ghost scan not found (status 404, code not_found)\n" + `{"error":{"status":404,"code":"not_found","message":"ghost scan not found"}}` + "\n",
			calls:  []string{"GET " + ghostListRoute},
		},
		{
			name: "a host that answers no scan route at all is not called an older server",
			routes: map[string]func(recordedRequest) fakeReply{
				"GET " + ghostListRoute: noRoute,
				"GET " + ghostScanRoute: noRoute,
			},
			want:  "error: request failed (status 404): 404 page not found\n" + `{"error":{"status":404,"message":"request failed: 404 page not found"}}` + "\n",
			calls: []string{"GET " + ghostListRoute, "GET " + ghostScanRoute},
		},
		{
			name: "another failure is passed on",
			routes: map[string]func(recordedRequest) fakeReply{
				"GET " + ghostListRoute: reply(http.StatusInternalServerError, map[string]any{"code": "internal_error", "message": "failed to list ghost scan dependencies"}),
			},
			want:  "error: failed to list ghost scan dependencies (status 500, code internal_error)\n" + `{"error":{"status":500,"code":"internal_error","message":"failed to list ghost scan dependencies"}}` + "\n",
			calls: []string{"GET " + ghostListRoute},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, api := newFakeAPI(t, tc.routes)
			runGhost(t, srv, "dependencies", ghostScan, "--product", depProduct, "--json").want(t, "", tc.want)
			if got := api.summary(); !slices.Equal(got, tc.calls) {
				t.Errorf("requests %v, want %v", got, tc.calls)
			}
		})
	}
}

func TestGhostBatch_SendsEachKindOfIDToItsOwnRoute(t *testing.T) {
	candidateFlags := []string{"--approve-ids", jsonOf(t, []string{ghostCandidateID}), "--reject-ids", jsonOf(t, []string{ghostOtherCandidateID})}
	dependencyFlags := []string{"--approve-dependency-ids", jsonOf(t, []string{depID}), "--reject-dependency-ids", jsonOf(t, []string{depOtherID})}
	candidateBody := `{"approve":["` + ghostCandidateID + `"],"reject":[{"id":"` + ghostOtherCandidateID + `","reason":"not real"}]}`
	dependencyBody := `{"approve":["` + depID + `"],"reject":[{"id":"` + depOtherID + `","reason":"not real"}]}`
	const (
		candidateAnswer  = `{"approved":1,"rejected":1}`
		dependencyAnswer = `{"approved":3,"rejected":2}`
	)
	for _, tc := range []struct {
		name       string
		flags      []string
		wantBodies map[string]string
		wantCalls  []string
		wantText   string
		wantJSON   string
	}{
		{
			name:       "candidates alone",
			flags:      candidateFlags,
			wantBodies: map[string]string{ghostCandidateBatch: candidateBody},
			wantCalls:  []string{"POST " + ghostCandidateBatch},
			wantText:   "Batch review complete: 1 approved, 1 rejected\n",
			wantJSON:   candidateAnswer,
		},
		{
			name:       "dependencies alone",
			flags:      dependencyFlags,
			wantBodies: map[string]string{ghostEdgeBatch: dependencyBody},
			wantCalls:  []string{"POST " + ghostEdgeBatch},
			wantText:   "Dependency review complete: 3 approved, 2 rejected\n",
			wantJSON:   `{"candidates":null,"dependencies":` + dependencyAnswer + `}`,
		},
		{
			name:       "both, the candidates first",
			flags:      append(slices.Clone(dependencyFlags), candidateFlags...),
			wantBodies: map[string]string{ghostCandidateBatch: candidateBody, ghostEdgeBatch: dependencyBody},
			wantCalls:  []string{"POST " + ghostCandidateBatch, "POST " + ghostEdgeBatch},
			wantText:   "Batch review complete: 1 approved, 1 rejected\nDependency review complete: 3 approved, 2 rejected\n",
			wantJSON:   `{"candidates":` + candidateAnswer + `,"dependencies":` + dependencyAnswer + `}`,
		},
		{
			name:       "empty candidate lists name nothing",
			flags:      append([]string{"--approve-ids", "[]", "--reject-ids", "[]"}, dependencyFlags...),
			wantBodies: map[string]string{ghostEdgeBatch: dependencyBody},
			wantCalls:  []string{"POST " + ghostEdgeBatch},
			wantText:   "Dependency review complete: 3 approved, 2 rejected\n",
			wantJSON:   `{"candidates":null,"dependencies":` + dependencyAnswer + `}`,
		},
		{
			name:       "an empty dependency list names nothing, and the JSON shape follows the flags",
			flags:      append([]string{"--reject-dependency-ids", "[]"}, candidateFlags...),
			wantBodies: map[string]string{ghostCandidateBatch: candidateBody},
			wantCalls:  []string{"POST " + ghostCandidateBatch},
			wantText:   "Batch review complete: 1 approved, 1 rejected\n",
			wantJSON:   `{"candidates":` + candidateAnswer + `,"dependencies":null}`,
		},
	} {
		for _, asJSON := range []bool{false, true} {
			name := tc.name
			if asJSON {
				name += " with --json"
			}
			t.Run(name, func(t *testing.T) {
				srv, api := newFakeAPI(t, map[string]func(recordedRequest) fakeReply{
					"POST " + ghostCandidateBatch: reply(http.StatusOK, candidateAnswer),
					"POST " + ghostEdgeBatch:      reply(http.StatusOK, dependencyAnswer),
				})
				args := append([]string{"batch", ghostScan, "--product", depProduct, "--reject-reason", "not real"}, tc.flags...)
				if asJSON {
					args = append(args, "--json")
				}
				got := runGhost(t, srv, args...)
				if !slices.Equal(api.summary(), tc.wantCalls) {
					t.Errorf("requests %v, want %v", api.summary(), tc.wantCalls)
				}
				for route, want := range tc.wantBodies {
					if body := api.only(t, http.MethodPost, route).Raw; !sameJSON(t, body, want) {
						t.Errorf("body of %s:\n%s\nwant:\n%s", route, body, want)
					}
				}
				if !asJSON {
					got.want(t, tc.wantText, "")
					return
				}
				got.want(t, got.stdout, "")
				if !sameJSON(t, got.stdout, tc.wantJSON) {
					t.Errorf("--json output:\n%s\nwant:\n%s", got.stdout, tc.wantJSON)
				}
			})
		}
	}
}

func TestGhostBatch_LeavesTheReasonOutWhenNoneIsGiven(t *testing.T) {
	srv, api := newFakeAPI(t, map[string]func(recordedRequest) fakeReply{
		"POST " + ghostEdgeBatch: reply(http.StatusOK, `{"approved":0,"rejected":1}`),
	})
	runGhost(t, srv, "batch", ghostScan, "--product", depProduct, "--reject-dependency-ids", jsonOf(t, []string{depID})).
		want(t, "Dependency review complete: 0 approved, 1 rejected\n", "")
	if body, want := api.only(t, http.MethodPost, ghostEdgeBatch).Raw, `{"approve":null,"reject":[{"id":"`+depID+`"}]}`; !sameJSON(t, body, want) {
		t.Errorf("body:\n%s\nwant:\n%s", body, want)
	}
}

func TestGhostBatch_SaysWhatIsSavedWhenTheSecondReviewFails(t *testing.T) {
	const saved = "the candidate review is saved (2 approved, 1 rejected), but the dependency review failed: "
	superseded := "ghost scan was superseded by a newer scan of the same repository and branch"
	for _, tc := range []struct {
		name     string
		routes   map[string]func(recordedRequest) fakeReply
		text     string
		jsonLine string
	}{
		{
			name: "the server refuses it",
			routes: map[string]func(recordedRequest) fakeReply{
				"POST " + ghostEdgeBatch: reply(http.StatusConflict, map[string]any{"code": "scan_superseded", "message": superseded}),
			},
			text:     "error: " + saved + superseded + " (status 409, code scan_superseded)\n",
			jsonLine: `{"error":{"status":409,"code":"scan_superseded","message":"` + saved + superseded + `"}}` + "\n",
		},
		{
			name: "an older server lacks the route",
			routes: map[string]func(recordedRequest) fakeReply{
				"POST " + ghostEdgeBatch: reply(http.StatusNotFound, ghostNoRoute),
				"GET " + ghostScanRoute:  reply(http.StatusOK, map[string]any{"id": ghostScan}),
			},
			text:     "error: " + saved + ghostUnknownEdges + "\n",
			jsonLine: `{"error":{"code":"unsupported","message":"` + saved + ghostUnknownEdges + `"}}` + "\n",
		},
	} {
		for _, asJSON := range []bool{false, true} {
			name := tc.name
			if asJSON {
				name += " with --json"
			}
			t.Run(name, func(t *testing.T) {
				routes := map[string]func(recordedRequest) fakeReply{
					"POST " + ghostCandidateBatch: reply(http.StatusOK, `{"approved":2,"rejected":1}`),
				}
				for route, handler := range tc.routes {
					routes[route] = handler
				}
				srv, api := newFakeAPI(t, routes)
				args := []string{"batch", ghostScan, "--product", depProduct, "--approve-ids", jsonOf(t, []string{ghostCandidateID}), "--approve-dependency-ids", jsonOf(t, []string{depID})}
				if asJSON {
					args = append(args, "--json")
				}
				got := runGhost(t, srv, args...)
				api.only(t, http.MethodPost, ghostCandidateBatch)
				api.only(t, http.MethodPost, ghostEdgeBatch)
				if !asJSON {
					got.want(t, "Batch review complete: 2 approved, 1 rejected\n", tc.text)
					return
				}
				got.want(t, got.stdout, tc.text+tc.jsonLine)
				if want := `{"candidates":{"approved":2,"rejected":1},"dependencies":null}`; !sameJSON(t, got.stdout, want) {
					t.Errorf("--json output:\n%s\nwant the saved review and null for the failed one:\n%s", got.stdout, want)
				}
			})
		}
	}
}

func TestGhostBatch_SendsNoDependencyReviewAfterAFailedCandidateReview(t *testing.T) {
	const refusal = "scan status is 'completed', expected 'review'"
	const message = "the candidate review failed, and the dependency review was not sent: " + refusal
	srv, api := newFakeAPI(t, map[string]func(recordedRequest) fakeReply{
		"POST " + ghostCandidateBatch: reply(http.StatusConflict, map[string]any{"code": "conflict", "message": refusal}),
	})
	runGhost(t, srv, "batch", ghostScan, "--product", depProduct, "--json",
		"--approve-ids", jsonOf(t, []string{ghostCandidateID}), "--approve-dependency-ids", jsonOf(t, []string{depID})).
		want(t, "", "error: "+message+" (status 409, code conflict)\n"+`{"error":{"status":409,"code":"conflict","message":"`+message+`"}}`+"\n")
	if want := []string{"POST " + ghostCandidateBatch}; !slices.Equal(api.summary(), want) {
		t.Errorf("requests %v, want %v", api.summary(), want)
	}
}

func TestGhostBatch_ClaimsNothingAboutAReviewWithoutAnAnswer(t *testing.T) {
	const candidateAnswer = `{"approved":2,"rejected":1}`
	for _, tc := range []struct {
		name       string
		lost       string
		wantCalls  []string
		wantText   string
		wantJSON   string
		wantPrefix string
	}{
		{
			name:       "the second request",
			lost:       ghostEdgeBatch,
			wantCalls:  []string{"POST " + ghostCandidateBatch, "POST " + ghostEdgeBatch},
			wantText:   "Batch review complete: 2 approved, 1 rejected\n",
			wantJSON:   `{"candidates":` + candidateAnswer + `,"dependencies":null}`,
			wantPrefix: "the candidate review is saved (2 approved, 1 rejected), but the dependency review got no answer, so it may be saved or not: ",
		},
		{
			name:       "the first request",
			lost:       ghostCandidateBatch,
			wantCalls:  []string{"POST " + ghostCandidateBatch},
			wantPrefix: "the candidate review got no answer, so it may be saved or not, and the dependency review was not sent: ",
		},
	} {
		for _, asJSON := range []bool{false, true} {
			name := tc.name
			if asJSON {
				name += " with --json"
			}
			t.Run(name, func(t *testing.T) {
				routes := map[string]func(recordedRequest) fakeReply{
					"POST " + ghostCandidateBatch: reply(http.StatusOK, candidateAnswer),
				}
				routes["POST "+tc.lost] = func(recordedRequest) fakeReply { return fakeReply{Abort: true} }
				srv, api := newFakeAPI(t, routes)
				args := []string{"batch", ghostScan, "--product", depProduct, "--approve-ids", jsonOf(t, []string{ghostCandidateID}), "--approve-dependency-ids", jsonOf(t, []string{depID})}
				if asJSON {
					args = append(args, "--json")
				}
				got := runGhost(t, srv, args...)
				var lost *url.Error
				if !errors.As(got.err, &lost) || !strings.HasPrefix(got.err.Error(), tc.wantPrefix) {
					t.Errorf("error = %v, want the lost connection after %q", got.err, tc.wantPrefix)
				}
				if !slices.Equal(api.summary(), tc.wantCalls) {
					t.Errorf("requests %v, want %v", api.summary(), tc.wantCalls)
				}
				switch {
				case !asJSON || tc.wantJSON == "":
					if got.stdout != tc.wantText {
						t.Errorf("stdout:\n%q\nwant:\n%q", got.stdout, tc.wantText)
					}
				case !sameJSON(t, got.stdout, tc.wantJSON):
					t.Errorf("--json output:\n%s\nwant:\n%s", got.stdout, tc.wantJSON)
				}
			})
		}
	}
}

func TestGhostBatch_ReportsASavedReviewWhoseLineCannotBePrinted(t *testing.T) {
	broken := errors.New("broken pipe")
	srv, api := newFakeAPI(t, map[string]func(recordedRequest) fakeReply{
		"POST " + ghostCandidateBatch: reply(http.StatusOK, `{"approved":1,"rejected":0}`),
	})
	f, _ := testFactory(srv)
	f.Out = failingWriter{err: broken}
	cmd := NewGhostCmd(f)
	cmd.SetErr(&bytes.Buffer{})
	err := runCmd(t, cmd, "batch", ghostScan, "--product", depProduct,
		"--approve-ids", jsonOf(t, []string{ghostCandidateID}), "--approve-dependency-ids", jsonOf(t, []string{depID}))
	if want := "the candidate review is saved (1 approved, 0 rejected), but the dependency review was not sent: broken pipe"; !errors.Is(err, broken) || err.Error() != want {
		t.Errorf("error = %v, want %q", err, want)
	}
	api.only(t, http.MethodPost, ghostCandidateBatch)
}

func TestGhostBatch_ChecksEveryIDListBeforeTheFirstRequest(t *testing.T) {
	valid := jsonOf(t, []string{ghostCandidateID})
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"no list at all", nil, "at least one of --approve-ids, --reject-ids, --approve-dependency-ids or --reject-dependency-ids is required"},
		{"a reason alone", []string{"--reject-reason", "x"}, "at least one of --approve-ids, --reject-ids, --approve-dependency-ids or --reject-dependency-ids is required"},
		{"empty lists", []string{"--approve-ids", "[]", "--reject-dependency-ids", "[]"}, "at least one of --approve-ids, --reject-ids, --approve-dependency-ids or --reject-dependency-ids is required"},
		{"given but empty candidate list", []string{"--approve-ids", "", "--approve-dependency-ids", valid}, "--approve-ids must be a JSON array of UUIDs: unexpected end of JSON input"},
		{"given but empty dependency list", []string{"--approve-ids", valid, "--reject-dependency-ids", ""}, "--reject-dependency-ids must be a JSON array of UUIDs: unexpected end of JSON input"},
		{"candidate approve list is no array", []string{"--approve-ids", "{}", "--approve-dependency-ids", valid}, "--approve-ids must be a JSON array of UUIDs: json: cannot unmarshal object into Go value of type []string"},
		{"candidate reject list is no array", []string{"--reject-ids", "x", "--approve-dependency-ids", valid}, "--reject-ids must be a JSON array of UUIDs: invalid character 'x' looking for beginning of value"},
		{"approve list is no array", []string{"--approve-ids", valid, "--approve-dependency-ids", `"` + depID + `"`}, "--approve-dependency-ids must be a JSON array of UUIDs: json: cannot unmarshal string into Go value of type []string"},
		{"reject list is no array", []string{"--approve-ids", valid, "--reject-dependency-ids", "{}"}, "--reject-dependency-ids must be a JSON array of UUIDs: json: cannot unmarshal object into Go value of type []string"},
		{"approve list holds no UUID", []string{"--approve-ids", valid, "--approve-dependency-ids", `["checkout"]`}, `--approve-dependency-ids must be a JSON array of UUIDs, got "checkout"`},
		{"reject list holds no UUID", []string{"--approve-ids", valid, "--reject-dependency-ids", `["` + depID + `","x"]`}, `--reject-dependency-ids must be a JSON array of UUIDs, got "x"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, api := newFakeAPI(t, nil)
			runGhost(t, srv, append([]string{"batch", ghostScan, "--product", depProduct}, tc.args...)...).want(t, "", "error: "+tc.want+"\n")
			if len(api.calls()) != 0 {
				t.Errorf("sent %v, want no request", api.summary())
			}
		})
	}
}

func TestGhostDecisions_PassOnTheRefusalOfAnAPIKey(t *testing.T) {
	const refusal = "this decision needs a person signed in through the browser or the zensu CLI; API keys and other OAuth clients cannot make it"
	for _, tc := range []struct {
		name  string
		route string
		args  []string
	}{
		{"a review of candidates", ghostCandidateBatch, []string{"batch", ghostScan, "--approve-ids", jsonOf(t, []string{ghostCandidateID})}},
		{"a review of dependencies", ghostEdgeBatch, []string{"batch", ghostScan, "--approve-dependency-ids", jsonOf(t, []string{depID})}},
		{"an apply", ghostApplyRoute, []string{"apply", ghostScan}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, api := newFakeAPI(t, map[string]func(recordedRequest) fakeReply{
				"POST " + tc.route: reply(http.StatusForbidden, map[string]any{"code": "interactive_user_required", "message": refusal}),
			})
			runGhost(t, srv, append(tc.args, "--product", depProduct, "--json")...).want(t, "",
				"error: "+refusal+" (status 403, code interactive_user_required)\n"+`{"error":{"status":403,"code":"interactive_user_required","message":"`+refusal+`"}}`+"\n")
			if want := []string{"POST " + tc.route}; !slices.Equal(api.summary(), want) {
				t.Errorf("requests %v, want %v", api.summary(), want)
			}
		})
	}
}

func ghostApplied(features, created, existing, skipped int, warnings ...map[string]any) map[string]any {
	return map[string]any{
		"featuresCreated": features, "featuresEnriched": 0, "componentsCreated": 0,
		"dependenciesCreated": created, "dependenciesExisting": existing, "dependenciesSkipped": skipped,
		"details": []any{}, "warnings": append([]map[string]any{}, warnings...),
	}
}

func ghostDependencyWarning(code, message, dependent, prerequisite string) map[string]any {
	return map[string]any{"code": code, "message": message, "dependentSlug": dependent, "prerequisiteSlug": prerequisite}
}

func TestGhostApply_NamesTheDependencyCounts(t *testing.T) {
	escape, override := string(rune(0x1b)), string(rune(0x202e))
	const (
		prefix = "Applied scan " + ghostScan + ": "
		cycle  = "the dependency of 'payments' on 'checkout' was not created: this dependency would close a cycle of requires dependencies"
		orphan = "the dependency of 'reports' on 'payments' was not created: 'reports' is neither an applied candidate of this scan nor an active feature of this product"
	)
	for _, tc := range []struct {
		name   string
		body   map[string]any
		stdout string
		stderr string
	}{
		{
			name: "each skipped dependency is one warning that names both features",
			body: ghostApplied(2, 4, 1, 2,
				ghostDependencyWarning("dependency_cycle", cycle, "payments", "checkout"),
				ghostDependencyWarning("dependency_unresolved", orphan, "reports", "payments")),
			stdout: "2 features created, 0 enriched, 0 components created, 4 dependencies created, 1 existing, 2 skipped\n",
			stderr: "warning: " + cycle + "\nwarning: " + orphan + "\n",
		},
		{
			name: "a message that leaves a feature out gets both names",
			body: ghostApplied(1, 0, 0, 3,
				ghostDependencyWarning("dependency_limit_reached", "'reports' has 500 dependencies already", "reports", "payments"),
				ghostDependencyWarning("dependency_self", "a feature cannot depend on itself", "self", "feature"),
				ghostDependencyWarning("dependency_unresolved", " ", "gifts", "coupons")),
			stdout: "1 features created, 0 enriched, 0 components created, 0 dependencies created, 0 existing, 3 skipped\n",
			stderr: "warning: the dependency of 'reports' on 'payments': 'reports' has 500 dependencies already\n" +
				"warning: the dependency of 'self' on 'feature': a feature cannot depend on itself\n" +
				"warning: the dependency of 'gifts' on 'coupons': no reason given\n",
		},
		{
			name: "a warning about a dependency that was not skipped does not call it skipped",
			body: ghostApplied(1, 0, 1, 0,
				ghostDependencyWarning("dependency_noted", "it was added by hand before", "reports", "payments")),
			stdout: "1 features created, 0 enriched, 0 components created, 0 dependencies created, 1 existing, 0 skipped\n",
			stderr: "warning: the dependency of 'reports' on 'payments': it was added by hand before\n",
		},
		{
			name: "a warning about something else stays as it is",
			body: ghostApplied(1, 1, 0, 0,
				map[string]any{"code": "repository_unresolved", "message": "the scan repository could not be resolved"}),
			stdout: "1 features created, 0 enriched, 0 components created, 1 dependencies created, 0 existing, 0 skipped\n",
			stderr: "warning: the scan repository could not be resolved\n",
		},
		{
			name: "control characters in a slug or a message never reach the terminal",
			body: ghostApplied(0, 0, 0, 1,
				ghostDependencyWarning("dependency_self", "no"+escape+"[2J\nself", "check"+override+"out", "pay"+escape+"[31mments")),
			stdout: "0 features created, 0 enriched, 0 components created, 0 dependencies created, 0 existing, 1 skipped\n",
			stderr: "warning: the dependency of 'checkout' on 'pay[31mments': no[2Jself\n",
		},
		{
			name:   "an apply of dependencies alone",
			body:   ghostApplied(0, 3, 0, 0),
			stdout: "0 features created, 0 enriched, 0 components created, 3 dependencies created, 0 existing, 0 skipped\n",
		},
		{
			name:   "an apply that found nothing approved says that it only completed the scan",
			body:   ghostApplied(0, 0, 0, 0),
			stdout: "0 features created, 0 enriched, 0 components created, 0 dependencies created, 0 existing, 0 skipped; nothing approved was waiting, so the apply only completed the scan\n",
		},
		{
			name:   "an older server sends no dependency counts, so none are printed",
			body:   map[string]any{"featuresCreated": 3, "featuresEnriched": 1, "componentsCreated": 2, "warnings": []any{}},
			stdout: "3 features created, 1 enriched, 2 components created\n",
		},
		{
			name:   "zeros of an older server claim nothing about dependencies or the scan",
			body:   map[string]any{"featuresCreated": 0, "featuresEnriched": 0, "componentsCreated": 0},
			stdout: "0 features created, 0 enriched, 0 components created\n",
		},
	} {
		routes := map[string]func(recordedRequest) fakeReply{"POST " + ghostApplyRoute: reply(http.StatusOK, tc.body)}
		t.Run(tc.name, func(t *testing.T) {
			srv, api := newFakeAPI(t, routes)
			runGhost(t, srv, "apply", ghostScan, "--product", depProduct).want(t, prefix+tc.stdout, tc.stderr)
			if body := api.only(t, http.MethodPost, ghostApplyRoute).Raw; body != "" {
				t.Errorf("apply sent the body %q, want none, so everything approved is applied", body)
			}
		})
		t.Run(tc.name+" with --json", func(t *testing.T) {
			srv, _ := newFakeAPI(t, routes)
			got := runGhost(t, srv, "apply", ghostScan, "--product", depProduct, "--json")
			got.want(t, got.stdout, "")
			if !sameJSON(t, got.stdout, jsonOf(t, tc.body)) {
				t.Errorf("--json output:\n%s\nwant the server's response unchanged:\n%s", got.stdout, jsonOf(t, tc.body))
			}
		})
	}
}
