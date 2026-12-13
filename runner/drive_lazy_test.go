package main

import (
	"net/http"
	"testing"
)

// A lazy entry (outside the eager window of a large space) stays not local whatever its size: no download, listed in
// .drive-index and as not local in the status; `drive get` (materialize) brings it in like a large file.
func TestDriveLazyEntryStaysNotLocalUntilFetched(t *testing.T) {
	tr := newDriveRunner(t, nil)
	session, answer := tr.claimDrive(map[string]any{
		"spaceId": 7, "cursor": 100,
		"entries": []map[string]any{
			{"path": "notes/a.txt", "nodeId": 1, "versionId": 11, "sha256": shaOf("alpha\n"), "size": 6},
			{"path": "pictures/p1.png", "nodeId": 2, "versionId": 21, "sha256": shaOf("png-one"), "size": 7, "lazy": true},
		},
	})
	drive := answer["drive"].(map[string]any)
	if needed := drive["needBlobs"].([]any); len(needed) != 1 || needed[0].(map[string]any)["sha256"] != shaOf("alpha\n") {
		t.Fatalf("only the eager entry is needed: %v", drive["needBlobs"])
	}
	tr.putBlob(session, "alpha\n")
	tr.call("POST", "/v1/sessions/"+session+"/drive/materialize", map[string]any{"items": []any{}})
	if got := tr.shellOut(session, "test -e pictures/p1.png && echo local || echo missing; cut -f1 .drive-index | tail -n +3"); got != "missing\npictures/p1.png" {
		t.Fatalf("lazy entry in the tree: %q", got)
	}
	status, view := tr.call("GET", "/v1/sessions/"+session+"/drive/status", nil)
	if status != http.StatusOK || view["notLocalFiles"].(float64) != 1 {
		t.Fatalf("status: %d %v", status, view["notLocalFiles"])
	}
	tr.putBlob(session, "png-one")
	status, fetched := tr.call("POST", "/v1/sessions/"+session+"/drive/materialize", map[string]any{"items": []any{map[string]any{"path": "pictures/p1.png"}}})
	if status != http.StatusOK || len(stringsOf(fetched["applied"])) != 1 {
		t.Fatalf("drive get of a lazy entry: %d %v", status, fetched)
	}
	if got := tr.shellOut(session, "cat pictures/p1.png"); got != "png-one" {
		t.Fatalf("fetched content: %q", got)
	}
}
