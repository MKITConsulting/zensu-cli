package cmd

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
)

const (
	ghostNoCandidate = "00000000-0000-0000-0000-000000000000"
	ghostEdgeID      = "eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee"

	ghostShownCandidates = `["` + ghostCandidateID + `","` + ghostOtherCandidateID + `"]`
	ghostShownEdges      = `["` + ghostEdgeID + `"]`

	ghostCheckRequest = `{"applyIds":["` + ghostNoCandidate + `"],"expected":{"candidateIds":["` + ghostNoCandidate + `"],"dependencyIds":[]}}`

	ghostChangedMessage = "the approved candidates or dependencies of the scan changed after they were read; read them again before you apply"
	ghostClosedMessage  = "scan status is 'completed', expected 'review'"
	ghostUncheckedError = "this server does not compare the scan with the expected ids, so nothing was applied; that needs a Zensu backend newer than v0.137.0"
)

func ghostRefusal(status int, code, message string) fakeReply {
	return fakeReply{Status: status, Body: map[string]any{"code": code, "message": message}}
}

func ghostExpectArgs(extra ...string) []string {
	return append([]string{"apply", ghostScan, "--product", depProduct, "--expect-candidate-ids", ghostShownCandidates, "--expect-dependency-ids", ghostShownEdges}, extra...)
}

func ghostApplyServer(check, apply fakeReply) map[string]func(recordedRequest) fakeReply {
	return map[string]func(recordedRequest) fakeReply{"POST " + ghostApplyRoute: func(r recordedRequest) fakeReply {
		if strings.Contains(r.Raw, `"applyIds"`) {
			return check
		}
		return apply
	}}
}

func TestGhostApply_SendsTheStateThatWasShown(t *testing.T) {
	checks := ghostRefusal(http.StatusConflict, "scan_changed", ghostChangedMessage)
	applied := ghostApplied(2, 1, 0, 0)
	const summary = "Applied scan " + ghostScan + ": 2 features created, 0 enriched, 0 components created, 1 dependencies created, 0 existing, 0 skipped\n"
	for _, tc := range []struct {
		name  string
		args  []string
		body  string
		query url.Values
	}{
		{
			name:  "both lists",
			args:  ghostExpectArgs(),
			body:  `{"expected":{"candidateIds":` + ghostShownCandidates + `,"dependencyIds":` + ghostShownEdges + `}}`,
			query: url.Values{},
		},
		{
			name:  "an empty list says that nothing waits there",
			args:  []string{"apply", ghostScan, "--product", depProduct, "--expect-candidate-ids", "[]", "--expect-dependency-ids", ghostShownEdges},
			body:  `{"expected":{"candidateIds":[],"dependencyIds":` + ghostShownEdges + `}}`,
			query: url.Values{},
		},
		{
			name:  "two empty lists only complete the scan",
			args:  []string{"apply", ghostScan, "--product", depProduct, "--expect-candidate-ids", "[]", "--expect-dependency-ids", " [ ] "},
			body:  `{"expected":{"candidateIds":[],"dependencyIds":[]}}`,
			query: url.Values{},
		},
		{
			name:  "next to --enrich-existing",
			args:  ghostExpectArgs("--enrich-existing"),
			body:  `{"expected":{"candidateIds":` + ghostShownCandidates + `,"dependencyIds":` + ghostShownEdges + `}}`,
			query: url.Values{"enrich_existing": {"true"}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, api := newFakeAPI(t, ghostApplyServer(checks, fakeReply{Body: applied}))
			runGhost(t, srv, tc.args...).want(t, summary, "")
			calls := api.calls()
			if len(calls) != 2 {
				t.Fatalf("requests = %v, want the check and then the apply", api.summary())
			}
			if !sameJSON(t, calls[0].Raw, ghostCheckRequest) {
				t.Errorf("check = %s, want %s", calls[0].Raw, ghostCheckRequest)
			}
			if !sameJSON(t, calls[1].Raw, tc.body) {
				t.Errorf("apply = %s, want %s", calls[1].Raw, tc.body)
			}
			if got := calls[1].Query.Encode(); got != tc.query.Encode() {
				t.Errorf("apply query = %q, want %q", got, tc.query.Encode())
			}
		})
	}
	t.Run("--json prints the response of the apply alone", func(t *testing.T) {
		srv, _ := newFakeAPI(t, ghostApplyServer(checks, fakeReply{Body: applied}))
		got := runGhost(t, srv, ghostExpectArgs("--json")...)
		got.want(t, got.stdout, "")
		if !sameJSON(t, got.stdout, jsonOf(t, applied)) {
			t.Errorf("--json output:\n%s\nwant the server's response unchanged:\n%s", got.stdout, jsonOf(t, applied))
		}
	})
}

func TestGhostApply_ReadsTheExpectedIDsFromFilesAndStdin(t *testing.T) {
	candidates, dependencies := ghostShownCandidates+"\n", ghostShownEdges+"\n"
	for _, tc := range []struct {
		name  string
		args  []string
		stdin string
	}{
		{"both from files", []string{"--expect-candidate-ids-file", writeValueFile(t, candidates), "--expect-dependency-ids-file", writeValueFile(t, dependencies)}, "stdin is not the source"},
		{"candidates from stdin", []string{"--expect-candidate-ids-file", "-", "--expect-dependency-ids", ghostShownEdges}, candidates},
		{"dependencies from stdin", []string{"--expect-candidate-ids", ghostShownCandidates, "--expect-dependency-ids-file", "-"}, dependencies},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, api := newFakeAPI(t, ghostApplyServer(ghostRefusal(http.StatusConflict, "scan_changed", ghostChangedMessage), fakeReply{Body: ghostApplied(2, 1, 0, 0)}))
			f, _ := testFactory(srv)
			cmd := NewGhostCmd(f)
			cmd.SetIn(strings.NewReader(tc.stdin))
			if err := runCmd(t, cmd, slices.Concat([]string{"apply", ghostScan, "--product", depProduct}, tc.args)...); err != nil {
				t.Fatal(err)
			}
			calls := api.calls()
			want := `{"expected":{"candidateIds":` + ghostShownCandidates + `,"dependencyIds":` + ghostShownEdges + `}}`
			if len(calls) != 2 || !sameJSON(t, calls[1].Raw, want) {
				t.Errorf("requests = %+v, want the check and then %s", calls, want)
			}
		})
	}
}

func TestGhostApply_RefusesAScanThatChangedAfterItWasShown(t *testing.T) {
	changed := ghostRefusal(http.StatusConflict, "scan_changed", ghostChangedMessage)
	const text = "error: nothing was applied: " + ghostChangedMessage + " (status 409, code scan_changed)\n"
	for _, tc := range []struct {
		name   string
		args   []string
		stderr string
	}{
		{"as text", ghostExpectArgs(), text},
		{"with --json", ghostExpectArgs("--json"), text + `{"error":{"status":409,"code":"scan_changed","message":"nothing was applied: ` + ghostChangedMessage + `"}}` + "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, api := newFakeAPI(t, ghostApplyServer(changed, changed))
			runGhost(t, srv, tc.args...).want(t, "", tc.stderr)
			if got := api.count(http.MethodPost, ghostApplyRoute); got != 2 {
				t.Errorf("requests = %d, want the check and one apply, never a retry", got)
			}
		})
	}
}

func TestGhostApply_NeverAppliesOnAServerThatIgnoresTheLists(t *testing.T) {
	const line = "error: " + ghostUncheckedError + "\n"
	for _, tc := range []struct {
		name  string
		check fakeReply
	}{
		{"it refuses the unknown candidate", ghostRefusal(http.StatusBadRequest, "bad_request", "candidate "+ghostNoCandidate+" not found or not approved")},
		{"nothing is approved yet", ghostRefusal(http.StatusBadRequest, "bad_request", "no approved candidates or dependencies to apply")},
		{"its refusal has no code", fakeReply{Status: http.StatusBadRequest, Body: map[string]any{"error": "candidate not found or not approved"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, api := newFakeAPI(t, ghostApplyServer(tc.check, fakeReply{Body: ghostApplied(3, 2, 0, 0)}))
			runGhost(t, srv, ghostExpectArgs()...).want(t, "", line)
			if got := api.only(t, http.MethodPost, ghostApplyRoute).Raw; !sameJSON(t, got, ghostCheckRequest) {
				t.Errorf("request = %s, want only the check", got)
			}
			runGhost(t, srv, ghostExpectArgs("--json")...).want(t, "", line+`{"error":{"code":"unsupported","message":"`+ghostUncheckedError+`"}}`+"\n")
		})
	}
}

func TestGhostApply_StopsWhenTheCheckEndsInAnythingElse(t *testing.T) {
	for _, tc := range []struct {
		name   string
		check  fakeReply
		stderr string
	}{
		{"a completed scan", ghostRefusal(http.StatusConflict, "scan_not_in_review", ghostClosedMessage), "error: " + ghostClosedMessage + " (status 409, code scan_not_in_review)\n"},
		{"a completed scan on an older server", ghostRefusal(http.StatusConflict, "conflict", ghostClosedMessage), "error: " + ghostClosedMessage + " (status 409, code conflict)\n"},
		{"a superseded scan", ghostRefusal(http.StatusConflict, "scan_superseded", "ghost scan was superseded"), "error: ghost scan was superseded (status 409, code scan_superseded)\n"},
		{"an API key", ghostRefusal(http.StatusForbidden, "interactive_user_required", "a person has to decide"), "error: a person has to decide (status 403, code interactive_user_required)\n"},
		{"an unknown scan", ghostRefusal(http.StatusNotFound, "not_found", "ghost scan not found"), "error: ghost scan not found (status 404, code not_found)\n"},
		{"a busy scan", ghostRefusal(http.StatusServiceUnavailable, "resource_busy", "try again"), "error: try again (status 503, code resource_busy)\n"},
		{"a server that takes the apply it has to refuse", fakeReply{Body: ghostApplied(3, 2, 0, 0)}, "error: this server ran the apply without comparing the scan with the expected ids; look at the scan before you go on\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, api := newFakeAPI(t, ghostApplyServer(tc.check, fakeReply{Body: ghostApplied(3, 2, 0, 0)}))
			runGhost(t, srv, ghostExpectArgs()...).want(t, "", tc.stderr)
			if got := api.only(t, http.MethodPost, ghostApplyRoute).Raw; !sameJSON(t, got, ghostCheckRequest) {
				t.Errorf("request = %s, want only the check", got)
			}
		})
	}
	t.Run("no answer", func(t *testing.T) {
		srv, api := newFakeAPI(t, ghostApplyServer(fakeReply{Abort: true}, fakeReply{Body: ghostApplied(3, 2, 0, 0)}))
		got := runGhost(t, srv, ghostExpectArgs()...)
		if got.err == nil || got.stdout != "" {
			t.Errorf("outcome = %+v, want a failure without output", got)
		}
		for _, call := range api.calls() {
			if !sameJSON(t, call.Raw, ghostCheckRequest) {
				t.Errorf("request = %s, want only the check", call.Raw)
			}
		}
	})
}

func TestGhostApply_NeverTakesATypoInAnIDForAnOlderServer(t *testing.T) {
	expect := []string{"--expect-candidate-ids", ghostShownCandidates, "--expect-dependency-ids", ghostShownEdges}
	for _, tc := range []struct {
		name string
		args []string
		err  string
	}{
		{"the scan id", []string{"apply", "7777", "--product", depProduct}, `the scan id must be a UUID, got "7777"`},
		{"the product id", []string{"apply", ghostScan, "--product", "shop"}, `--product must be a UUID, got "shop"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, api := newFakeAPI(t, map[string]func(recordedRequest) fakeReply{})
			runGhost(t, srv, slices.Concat(tc.args, expect)...).want(t, "", "error: "+tc.err+"\n")
			if calls := api.summary(); len(calls) != 0 {
				t.Errorf("requests = %v, want none", calls)
			}
		})
	}
}

func TestGhostApply_ChecksTheExpectedListsBeforeAnyRequest(t *testing.T) {
	const together = "--expect-candidate-ids and --expect-dependency-ids go together; pass '[]' when one of them names nothing"
	for _, tc := range []struct {
		name string
		args []string
		err  string
	}{
		{"candidates without dependencies", []string{"--expect-candidate-ids", ghostShownCandidates}, together},
		{"dependencies without candidates", []string{"--expect-dependency-ids", ghostShownEdges}, together},
		{"an empty candidate value", []string{"--expect-candidate-ids", "", "--expect-dependency-ids", "[]"}, "--expect-candidate-ids must be a JSON array of UUIDs: "},
		{"an empty dependency value", []string{"--expect-candidate-ids", "[]", "--expect-dependency-ids", ""}, "--expect-dependency-ids must be a JSON array of UUIDs: "},
		{"no array", []string{"--expect-candidate-ids", ghostCandidateID, "--expect-dependency-ids", "[]"}, "--expect-candidate-ids must be a JSON array of UUIDs: "},
		{"a null never counts as an empty list", []string{"--expect-candidate-ids", "null", "--expect-dependency-ids", "[]"}, "--expect-candidate-ids must be a JSON array of UUIDs, got null"},
		{"a null dependency list", []string{"--expect-candidate-ids", "[]", "--expect-dependency-ids", "null"}, "--expect-dependency-ids must be a JSON array of UUIDs, got null"},
		{"a slug instead of a candidate id", []string{"--expect-candidate-ids", `["checkout"]`, "--expect-dependency-ids", "[]"}, `--expect-candidate-ids must be a JSON array of UUIDs, got "checkout"`},
		{"a slug instead of a dependency id", []string{"--expect-candidate-ids", "[]", "--expect-dependency-ids", `["checkout"]`}, `--expect-dependency-ids must be a JSON array of UUIDs, got "checkout"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, api := newFakeAPI(t, map[string]func(recordedRequest) fakeReply{})
			got := runGhost(t, srv, slices.Concat([]string{"apply", ghostScan, "--product", depProduct}, tc.args)...)
			if got.err == nil || !strings.HasPrefix(got.err.Error(), tc.err) {
				t.Errorf("error = %v, want prefix %q", got.err, tc.err)
			}
			if got.stdout != "" || len(api.calls()) != 0 {
				t.Errorf("stdout %q and requests %v, want neither", got.stdout, api.summary())
			}
		})
	}
}
