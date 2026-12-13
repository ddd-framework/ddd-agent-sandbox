package main

import (
	"net/http"
	"os"
	"path"
	"path/filepath"
	"syscall"
	"testing"
)

// TestPinnedStreamedFileShowsAsLinkToItsRealCopy: a pinned local file of a streamed mount with a real copy is a
// symlink in the placeholder file system whose relative target resolves to the copy below DrivePinnedDir (a FUSE file
// cannot be memory-mapped under gVisor: typst's fonts were "unknown font family"); unpinned local files stay FUSE files.
func TestPinnedStreamedFileShowsAsLinkToItsRealCopy(t *testing.T) {
	state := streamedState()
	state.Mounts["library"].Pinned = []string{"Brand/Fonts"}
	state.PinnedCopies = map[string]string{pinnedCopyPath("library", "Brand/Fonts/Sans.ttf"): "cc"}
	service := &fuseService{}
	service.publish(state)
	view := service.view("library")
	font := view.files["Brand/Fonts/Sans.ttf"]
	if font.linkTarget == "" {
		t.Fatalf("a pinned file with a copy is a link: %+v", font)
	}
	if resolved := path.Join(DriveSpacesDir, "library", "Brand/Fonts", font.linkTarget); resolved != ".drive-pinned/library/Brand/Fonts/Sans.ttf" {
		t.Fatalf("the link resolves to %q", resolved)
	}
	if view.files["readme.md"].linkTarget != "" {
		t.Fatal("an unpinned local file stays a FUSE file")
	}
	// a copy of another version is no copy of this file
	state.PinnedCopies = map[string]string{pinnedCopyPath("library", "Brand/Fonts/Sans.ttf"): "old"}
	service.publish(state)
	if service.view("library").files["Brand/Fonts/Sans.ttf"].linkTarget != "" {
		t.Fatal("a stale copy is never linked")
	}
}

// TestPinningAStreamedMountFolderWritesRealReadOnlyCopies: `drive pin` of a folder of a streamed mount writes a
// runner-owned 0444 copy of each of its files below DrivePinnedDir (never synced, not in the manifest); unpinning
// removes them.
func TestPinningAStreamedMountFolderWritesRealReadOnlyCopies(t *testing.T) {
	tr := newDriveRunner(t, nil)
	font := "font bytes"
	session, _ := tr.claimDrive(map[string]any{
		"spaceId": 7, "cursor": 100, "entries": []map[string]any{},
		"mounts": []map[string]any{{
			"name": "library", "spaceId": 9, "mode": "READ_ONLY", "spaceMd": "# Library\n", "cursor": 5,
			"entries": []map[string]any{
				{"path": "Brand/fonts/Sans.ttf", "nodeId": 90, "versionId": 901, "sha256": shaOf(font), "size": len(font)},
			},
		}},
	})
	sessionObject, err := tr.runner.Session(session)
	if err != nil {
		t.Fatal(err)
	}
	state := sessionObject.drive
	state.mutex.Lock()
	state.Streamed = true
	state.mutex.Unlock()
	tr.putBlob(session, font)
	status, pinned := tr.call("POST", "/v1/sessions/"+session+"/drive/pin", map[string]any{"folder": "drivespaces/library/Brand/fonts", "pinned": true,
		"items": []any{map[string]any{"path": "drivespaces/library/Brand/fonts/Sans.ttf"}}})
	if status != http.StatusOK || len(stringsOf(pinned["applied"])) != 1 {
		t.Fatalf("pin: %d %v", status, pinned)
	}
	copyFile := filepath.Join(tr.workspace, DrivePinnedDir, "library/Brand/fonts/Sans.ttf")
	content, err := os.ReadFile(copyFile)
	if err != nil || string(content) != font {
		t.Fatalf("copy: %q %v", content, err)
	}
	info, _ := os.Stat(copyFile)
	if info.Mode().Perm() != 0o444 || int(info.Sys().(*syscall.Stat_t).Uid) != os.Getuid() {
		t.Fatalf("the copy must be runner-owned 0444: %v", info.Mode())
	}
	_, manifest := tr.call("GET", "/v1/sessions/"+session+"/manifest", nil)
	for _, file := range stringsOf(manifest["files"]) {
		if file == DrivePinnedDir || len(file) > len(DrivePinnedDir) && file[:len(DrivePinnedDir)+1] == DrivePinnedDir+"/" {
			t.Fatalf("manifest lists %s", file)
		}
	}
	if !driveExcluded(nil, DrivePinnedDir+"/library/Brand/fonts/Sans.ttf") {
		t.Fatal("the copies are never part of the own drive")
	}
	status, _ = tr.call("POST", "/v1/sessions/"+session+"/drive/pin", map[string]any{"folder": "drivespaces/library/Brand/fonts", "pinned": false})
	if _, err := os.Stat(copyFile); status != http.StatusOK || !os.IsNotExist(err) {
		t.Fatalf("unpin keeps the copy: %d %v", status, err)
	}
}
