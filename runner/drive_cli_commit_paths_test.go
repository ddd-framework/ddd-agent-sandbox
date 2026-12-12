package main

import (
	"fmt"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// drive commit -m … <path>: the staged changes under the path, whatever their kind; a relative path that names no
// change from the shell's folder (work/<conversation>/) is taken from the workspace, as drive status lists it.
func TestSelectCommitChangesByPath(t *testing.T) {
	workspace := t.TempDir()
	session := &Session{config: Config{Workspace: workspace}, drive: &DriveState{Own: &DriveSpaceState{Entries: map[string]*DriveEntry{}}}}
	staged := []StatusChange{
		{Path: "reports/neu.md", Kind: ChangeAdded, Type: "file"},
		{Path: "reports/alt.md", Kind: ChangeModified, Type: "file"},
		{Path: "archiv/weg.md", Kind: ChangeDeleted, Type: "file"},
		{Path: "texte/neuer-name.md", Kind: ChangeRenamed, From: "entwurf/alter-name.md", Type: "file"},
		{Path: "work/conversation-7/scratch.py", Kind: ChangeAdded, Type: "file"},
	}
	shellFolder := filepath.Join(workspace, "work/conversation-7")
	pathsOf := func(changes []StatusChange) []string {
		paths := []string{}
		for _, change := range changes {
			paths = append(paths, change.Path)
		}
		return paths
	}
	cases := []struct {
		name      string
		cwd       string
		arguments []string
		changes   []string
		unmatched []string
	}{
		{"added file by path", workspace, []string{"reports/neu.md"}, []string{"reports/neu.md"}, []string{}},
		{"added file named from the workspace in the shell's folder", shellFolder, []string{"reports/neu.md"}, []string{"reports/neu.md"}, []string{}},
		{"modified file by path", shellFolder, []string{"reports/alt.md"}, []string{"reports/alt.md"}, []string{}},
		{"deleted file by path", workspace, []string{"archiv/weg.md"}, []string{"archiv/weg.md"}, []string{}},
		{"rename by its new path", workspace, []string{"texte/neuer-name.md"}, []string{"texte/neuer-name.md"}, []string{}},
		{"rename by its old path", workspace, []string{"entwurf/alter-name.md"}, []string{"texte/neuer-name.md"}, []string{}},
		{"folder takes every change below it", workspace, []string{"reports"}, []string{"reports/neu.md", "reports/alt.md"}, []string{}},
		{"absolute folder", shellFolder, []string{filepath.Join(workspace, "reports") + "/"}, []string{"reports/neu.md", "reports/alt.md"}, []string{}},
		{"a file of the shell's folder keeps its meaning", shellFolder, []string{"scratch.py"}, []string{"work/conversation-7/scratch.py"}, []string{}},
		{"the workspace takes all", shellFolder, []string{workspace}, pathsOf(staged), []string{}},
		{"path with no change", workspace, []string{"texte/unveraendert.md"}, []string{}, []string{"texte/unveraendert.md"}},
		{"one path with and one without changes", workspace, []string{"reports/neu.md", "leer"}, []string{"reports/neu.md"}, []string{"leer"}},
		{"no path takes all", shellFolder, nil, pathsOf(staged), []string{}},
	}
	for _, testCase := range cases {
		selection := session.selectCommitChanges(testCase.arguments, testCase.cwd, staged)
		if got := pathsOf(selection.Changes); !reflect.DeepEqual(got, testCase.changes) {
			t.Errorf("%s: changes %v, expected %v", testCase.name, got, testCase.changes)
		}
		if !reflect.DeepEqual(selection.Unmatched, testCase.unmatched) {
			t.Errorf("%s: unmatched %v, expected %v", testCase.name, selection.Unmatched, testCase.unmatched)
		}
	}
}

// The field report: a new file listed as "added" by drive status, committed by its path from the shell's folder.
func TestDriveCommitByPathTakesAnAddedFile(t *testing.T) {
	tr := newDriveRunner(t, nil)
	session, _ := tr.claimDrive(driveClaimBody())
	tr.putBlob(session, "alpha\n")
	tr.call("POST", "/v1/sessions/"+session+"/drive/materialize", map[string]any{"items": []any{}})
	tr.shellOut(session, "cd \"$WORKSPACE\" && mkdir -p reports work/conversation-7 && echo neu > reports/neu.md")
	if status := tr.shellOut(session, "cd \"$WORKSPACE\" && drive status"); !strings.Contains(status, "added") || !strings.Contains(status, "reports/neu.md") {
		t.Fatalf("status: %q", status)
	}
	answer := tr.exec(session, map[string]any{"command": "cd \"$WORKSPACE\"/work/conversation-7 && drive commit -m 'Bericht' reports/neu.md"})
	if answer["status"] != ExecDriveRequests {
		t.Fatalf("commit by path did not pause: %v", answer)
	}
	request := answer["driveRequests"].([]any)[0].(map[string]any)
	payload := request["payload"].(map[string]any)
	changes := payload["changes"].([]any)
	change := changes[0].(map[string]any)
	if len(changes) != 1 || change["path"] != "reports/neu.md" || change["kind"] != ChangeAdded || change["sha256"] != shaOf("neu\n") {
		t.Fatalf("commit request: %v", payload)
	}
	_, final := tr.call("POST", fmt.Sprintf("/v1/sessions/%s/execs/%d/continue", session, int(answer["seq"].(float64))), map[string]any{
		"responses": []map[string]any{{"requestId": request["requestId"], "ok": true, "commit": map[string]any{
			"committed": []map[string]any{{"path": "reports/neu.md", "nodeId": 9, "versionId": 90, "versionNumber": 1, "sha256": change["sha256"], "size": change["size"]}}}}}})
	if !strings.Contains(stdoutHead(final), "reports/neu.md v1") {
		t.Fatalf("commit result: %v", final)
	}
	// a path without changes says so; the other changes stay
	tr.shellOut(session, "cd \"$WORKSPACE\" && echo zwei > reports/zwei.md")
	answer = tr.exec(session, map[string]any{"command": "cd \"$WORKSPACE\" && drive commit -m x texte"})
	if answer["status"] == ExecDriveRequests {
		t.Fatalf("a path without changes paused: %v", answer)
	}
	if out := stdoutHead(answer); !strings.Contains(out, "no changes under texte") || !strings.Contains(out, "1 other uncommitted") {
		t.Fatalf("path without changes: %q", out)
	}
	if status, _ := tr.call("GET", "/v1/sessions/"+session+"/drive/status", nil); status != http.StatusOK {
		t.Fatalf("drive status after: %d", status)
	}
}
