package main

import (
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/hanwen/go-fuse/v2/fs"
	"github.com/hanwen/go-fuse/v2/fuse"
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

// TestPinnedFontsOfAStreamedMountAreMemoryMappableOnTheMountPath, from the field: a folder of fonts of a streamed
// mount, not local; `drive pin` asks the host, which answers with restore URLs; the runner fetches every file, writes
// its real copy and names it in the output. A program then maps the font on its MOUNT path: under gVisor a FUSE file
// cannot be mapped (ENOSYS: typst, fontconfig, sqlite, numpy memmap fail), the mount path is a symlink to the copy.
// With /dev/fuse the placeholder file system is mounted for real; without it the link the file system would answer
// is laid into the tree by hand.
func TestPinnedFontsOfAStreamedMountAreMemoryMappableOnTheMountPath(t *testing.T) {
	fonts := map[string]string{"Sans.ttf": strings.Repeat("S", 70000), "Serif.ttf": strings.Repeat("R", 5000)}
	proxy := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		io.WriteString(writer, fonts[path.Base(request.URL.Path)])
	}))
	defer proxy.Close()
	tr := newDriveRunner(t, func(config *Config) {
		config.TransferProxyURL = proxy.URL
		config.TransferProxyToken = "test-credential"
	})
	client, err := newTransferClient(tr.runner.config)
	if err != nil {
		t.Fatal(err)
	}
	tr.runner.transfer = client
	session, _ := tr.claimDrive(map[string]any{
		"spaceId": 7, "cursor": 100, "entries": []map[string]any{},
		"mounts": []map[string]any{{
			"name": "library", "spaceId": 9, "mode": "READ_ONLY", "spaceMd": "# Library\n", "cursor": 5,
			"entries": []map[string]any{
				{"path": "Brand/fonts/Sans.ttf", "nodeId": 90, "versionId": 901, "sha256": shaOf(fonts["Sans.ttf"]), "size": len(fonts["Sans.ttf"])},
				{"path": "Brand/fonts/Serif.ttf", "nodeId": 91, "versionId": 911, "sha256": shaOf(fonts["Serif.ttf"]), "size": len(fonts["Serif.ttf"])},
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
	for _, entry := range state.Mounts["library"].Entries {
		entry.Local = false
	}
	state.mutex.Unlock()
	os.RemoveAll(filepath.Join(tr.workspace, DriveSpacesDir, "library"))

	answer := tr.exec(session, map[string]any{"command": "drive pin drivespaces/library/Brand/fonts"})
	if answer["status"] != ExecDriveRequests {
		t.Fatalf("pin did not ask the host: %v", answer)
	}
	request := answer["driveRequests"].([]any)[0].(map[string]any)
	asked := request["payload"].(map[string]any)["items"].([]any)
	if request["verb"] != "pin" || len(asked) != 2 {
		t.Fatalf("pin must ask for every file below the folder: %v", request)
	}
	var materialize []map[string]any
	for _, item := range asked {
		requested := item.(map[string]any)
		materialize = append(materialize, map[string]any{"path": requested["path"], "sha256": requested["sha256"],
			"url": "https://bucket.example/" + path.Base(requested["path"].(string))})
	}
	_, final := tr.call("POST", fmt.Sprintf("/v1/sessions/%s/execs/%d/continue", session, int(answer["seq"].(float64))), map[string]any{
		"responses": []map[string]any{{"requestId": request["requestId"], "ok": true, "materialize": materialize}}})
	output := stdoutHead(final)
	if !strings.Contains(output, "updated 2 paths") || !strings.Contains(output, "real copies") ||
		!strings.Contains(output, "drivespaces/library/Brand/fonts/Sans.ttf -> .drive-pinned/library/Brand/fonts/Sans.ttf") {
		t.Fatalf("pin output: %q", output)
	}

	mountRoot := filepath.Join(tr.workspace, DriveSpacesDir)
	service := &fuseService{started: time.Now()}
	empty := map[string]*fuseView{}
	service.views.Store(&empty)
	state.mutex.Lock()
	service.publish(state)
	state.mutex.Unlock()
	os.MkdirAll(mountRoot, 0o755)
	if server, err := fs.Mount(mountRoot, &fuseRoot{service: service}, &fs.Options{MountOptions: fuse.MountOptions{
		Name: "drive", FsName: "drive", Logger: log.New(io.Discard, "", 0)}}); err == nil {
		defer server.Unmount()
		t.Log("placeholder file system mounted")
	} else {
		t.Logf("no FUSE (%v): the link of the placeholder file system is laid by hand", err)
		for name := range fonts {
			linkPath := filepath.Join(mountRoot, "library/Brand/fonts", name)
			os.MkdirAll(filepath.Dir(linkPath), 0o755)
			if err := os.Symlink(service.view("library").files["Brand/fonts/"+name].linkTarget, linkPath); err != nil {
				t.Fatal(err)
			}
		}
	}
	for name, content := range fonts {
		mountPath := filepath.Join(mountRoot, "library/Brand/fonts", name)
		if info, err := os.Lstat(mountPath); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("%s on the mount must be a link to its real copy: %v %v", name, info, err)
		}
		file, err := os.Open(mountPath)
		if err != nil {
			t.Fatal(err)
		}
		mapped, err := syscall.Mmap(int(file.Fd()), 0, len(content), syscall.PROT_READ, syscall.MAP_SHARED)
		file.Close()
		if err != nil {
			t.Fatalf("mmap of %s on the mount path: %v", name, err)
		}
		if string(mapped) != content {
			t.Fatalf("mapped content of %s differs", name)
		}
		syscall.Munmap(mapped)
	}
}
