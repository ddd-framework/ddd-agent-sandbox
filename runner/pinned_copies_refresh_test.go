package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// claimStreamedLibrary claims a drive whose library mount holds one pinned font and one unpinned file, both local
// (their blobs in the cache), served as a streamed mount.
func claimStreamedLibrary(t *testing.T, tr *testRunner, font, readme string) (*Session, *DriveState) {
	t.Helper()
	session, _ := tr.claimDrive(map[string]any{
		"spaceId": 7, "cursor": 100, "entries": []map[string]any{},
		"mounts": []map[string]any{{
			"name": "library", "spaceId": 9, "mode": "READ_ONLY", "spaceMd": "# Library\n", "cursor": 5,
			"entries": []map[string]any{
				{"path": "Brand/fonts/Sans.ttf", "nodeId": 90, "versionId": 901, "sha256": shaOf(font), "size": len(font)},
				{"path": "readme.md", "nodeId": 91, "versionId": 911, "sha256": shaOf(readme), "size": len(readme)},
			},
		}},
	})
	tr.putBlob(session, font)
	tr.putBlob(session, readme)
	sessionObject, err := tr.runner.Session(session)
	if err != nil {
		t.Fatal(err)
	}
	state := sessionObject.drive
	state.mutex.Lock()
	state.Streamed = true
	for _, entry := range state.Mounts["library"].Entries {
		entry.Local = true
	}
	state.Mounts["library"].Pinned = []string{"Brand/fonts"}
	state.mutex.Unlock()
	return sessionObject, state
}

// TestMirrorBudgetCountsThePinnedCopiesOfTheSameSync: the pinned copies are written before the budget is checked, so
// a copy made in this sync counts against the budget at once (before, the budget ran on the state without it and the
// tree stayed above the budget until the next sync).
func TestMirrorBudgetCountsThePinnedCopiesOfTheSameSync(t *testing.T) {
	tr := newDriveRunner(t, nil)
	font, readme := strings.Repeat("F", 4000), strings.Repeat("R", 1000)
	sessionObject, state := claimStreamedLibrary(t, tr, font, readme)
	state.mutex.Lock()
	defer state.mutex.Unlock()
	// cache (font + readme) fits; cache plus the font's copy does not
	state.MirrorBudgetBytes = state.cacheBytes() + int64(len(font)) - 1
	result := &PullResult{}
	sessionObject.finishSync(state, result)

	library := state.Mounts["library"]
	if state.PinnedCopies[pinnedCopyPath("library", "Brand/fonts/Sans.ttf")] != shaOf(font) {
		t.Fatalf("the pinned font has no copy: %v", state.PinnedCopies)
	}
	if library.Entries["readme.md"].Local {
		t.Fatalf("the budget did not see the copy: nothing evicted (%v)", result.Evicted)
	}
	if !library.Entries["Brand/fonts/Sans.ttf"].Local {
		t.Fatal("a pinned file is never evicted")
	}
}

// TestADeletedPinnedCopyNeverLeavesADanglingLink: a pinned copy deleted from the tree is served as a plain FUSE file on
// access (no link to a missing file) and written again by the next sync, which links it again.
func TestADeletedPinnedCopyNeverLeavesADanglingLink(t *testing.T) {
	tr := newDriveRunner(t, nil)
	font := "font bytes"
	sessionObject, state := claimStreamedLibrary(t, tr, font, "read me\n")
	service := &fuseService{}
	service.session.Store(sessionObject)
	state.mutex.Lock()
	defer state.mutex.Unlock()
	sessionObject.syncPinnedCopies(state)
	service.publish(state)
	view := service.view("library")
	if served, _ := service.servedFile(view, "Brand/fonts/Sans.ttf"); served.linkTarget == "" {
		t.Fatalf("a pinned file with its copy is a link: %+v", served)
	}

	copyFile := filepath.Join(tr.workspace, DrivePinnedDir, "library/Brand/fonts/Sans.ttf")
	if err := os.Remove(copyFile); err != nil {
		t.Fatal(err)
	}
	served, ok := service.servedFile(view, "Brand/fonts/Sans.ttf")
	if !ok || served.linkTarget != "" {
		t.Fatalf("a pinned file whose copy is gone must be served as a plain file, not a dangling link: %+v", served)
	}

	sessionObject.syncPinnedCopies(state)
	if content, err := os.ReadFile(copyFile); err != nil || string(content) != font {
		t.Fatalf("the refresh did not write the copy again: %q %v", content, err)
	}
	service.publish(state)
	if served, _ := service.servedFile(service.view("library"), "Brand/fonts/Sans.ttf"); served.linkTarget == "" {
		t.Fatal("the copy written again is linked again")
	}
}

// TestRootPinnedCopiesFolderIsNeverSynced: the root .drive-pinned folder (the folder itself and everything below)
// is outside the sync scan and the manifest; a folder of that name deeper in the own drive is an ordinary folder.
func TestRootPinnedCopiesFolderIsNeverSynced(t *testing.T) {
	tr := newDriveRunner(t, nil)
	session, _ := tr.claimDrive(driveClaimBody())
	sessionObject, err := tr.runner.Session(session)
	if err != nil {
		t.Fatal(err)
	}
	for _, relative := range []string{DrivePinnedDir + "/library/Brand/Sans.ttf", DrivePinnedDir + "/stray.txt", "notes/" + DrivePinnedDir + "/kept.txt"} {
		file := filepath.Join(tr.workspace, relative)
		os.MkdirAll(filepath.Dir(file), 0o755)
		if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, relative := range []string{DrivePinnedDir, DrivePinnedDir + "/stray.txt", DrivePinnedDir + "/library/Brand/Sans.ttf"} {
		if !driveExcluded(nil, relative) {
			t.Fatalf("%s must be excluded from the own drive", relative)
		}
	}
	if driveExcluded(nil, "notes/"+DrivePinnedDir+"/kept.txt") {
		t.Fatal("only the root folder is reserved")
	}

	state := sessionObject.drive
	state.mutex.Lock()
	scan, err := sessionObject.scanTree(state)
	state.mutex.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	var scanned []string
	for _, file := range scan.Files {
		scanned = append(scanned, file.Path)
		if file.Path == DrivePinnedDir || strings.HasPrefix(file.Path, DrivePinnedDir+"/") {
			t.Fatalf("the sync scan lists %s", file.Path)
		}
	}
	if !strings.Contains(strings.Join(scanned, "\n"), "notes/"+DrivePinnedDir+"/kept.txt") {
		t.Fatalf("a deeper folder of that name is synced: %v", scanned)
	}

	status, manifest := tr.call("GET", "/v1/sessions/"+session+"/manifest", nil)
	if status != http.StatusOK {
		t.Fatalf("manifest: %d %v", status, manifest)
	}
	for _, file := range stringsOf(manifest["files"]) {
		if file == DrivePinnedDir || strings.HasPrefix(file, DrivePinnedDir+"/") {
			t.Fatalf("the manifest lists %s", file)
		}
	}
}

// TestEscapeDisplayedPathEscapesControlAndBidiCharacters: control and text-direction characters of a path become
// visible \u{…} escapes; a clean path (umlauts, emoji, joiners) is unchanged.
func TestEscapeDisplayedPathEscapesControlAndBidiCharacters(t *testing.T) {
	cases := map[string]string{
		"drivespaces/library/Invoice‮fdp.exe": `drivespaces/library/Invoice\u{202E}fdp.exe`,
		"a\nforged line":                      `a\u{000A}forged line`,
		"tab\there\x7f":                       `tab\u{0009}here\u{007F}`,
		"c1\u0085x⁦y⁩":                        `c1\u{0085}x\u{2066}y\u{2069}`,
		"Grüße/👍‍.txt":                        "Grüße/👍‍.txt",
		"bad\xffbyte":                         "bad�byte",
	}
	for input, expected := range cases {
		if escaped := escapeDisplayedPath(input); escaped != expected {
			t.Errorf("escapeDisplayedPath(%q) = %q, want %q", input, escaped, expected)
		}
	}
}

// TestPinAndGetListsEscapeMountPaths: the lists of `drive pin` / `drive get` show a name with a text-direction
// character escaped, on the mount path and on the copy's path.
func TestPinAndGetListsEscapeMountPaths(t *testing.T) {
	state := streamedState()
	tricky := "Brand/Fonts/Invoice‮fdp.ttf"
	state.Mounts["library"].Entries[tricky] = &DriveEntry{Path: tricky, SHA256: "ee", Size: 5, Local: true}
	state.PinnedCopies = map[string]string{pinnedCopyPath("library", tricky): "ee"}
	state.Mounts["library"].Entries["readme\u2067.md"] = &DriveEntry{Path: "readme\u2067.md", SHA256: "ff", Size: 5, Local: true}
	session := &Session{drive: state}
	var out strings.Builder
	session.renderMappableForms(&out, []string{
		DriveSpacesDir + "/library/" + tricky,
		DriveSpacesDir + "/library/readme⁧.md",
	})
	output := out.String()
	if strings.ContainsAny(output, "‮⁧") {
		t.Fatalf("raw text-direction characters in the output: %q", output)
	}
	if !strings.Contains(output, `drivespaces/library/Brand/Fonts/Invoice\u{202E}fdp.ttf -> .drive-pinned/library/Brand/Fonts/Invoice\u{202E}fdp.ttf`) {
		t.Fatalf("copy line not escaped: %q", output)
	}
	if !strings.Contains(output, `  drivespaces/library/readme\u{2067}.md`) {
		t.Fatalf("streamed line not escaped: %q", output)
	}
}
