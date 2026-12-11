package main

import (
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// waitForState polls the runner state (the release runs in another goroutine).
func waitForState(t *testing.T, runner *Runner, state string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for runner.State() != state {
		if time.Now().After(deadline) {
			t.Fatalf("state %s not reached (now %s)", state, runner.State())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func boundSessionOf(t *testing.T, tr *testRunner, id string) *Session {
	t.Helper()
	session, err := tr.runner.Session(id)
	if err != nil {
		t.Fatal(err)
	}
	return session
}

// A call admitted before the release starts no helper after it: the gate closes with the move to releasing, the
// release waits for the admitted call, and the next session finds nothing of it.
func TestReleaseRefusesHelpersOfCallsAdmittedBefore(t *testing.T) {
	tr := newTestRunner(t, nil)
	api := &API{runner: tr.runner}
	first := boundSessionOf(t, tr, tr.claim("space-a"))
	end, admitted := first.Begin()
	if !admitted {
		t.Fatal("a call of an open session must be admitted")
	}
	released := make(chan error, 1)
	go func() { released <- tr.runner.Release(first.ID, "deleted") }()
	waitForState(t, tr.runner, StateReleasing)

	// the admitted call goes on: no helper of the old uid starts any more
	status, code, _ := api.writeSessionFile(first, "late.txt", strings.NewReader("late"), 4, "", "")
	if status != http.StatusInternalServerError || code != "FILE_OPERATION_FAILED" {
		t.Fatalf("a write after the release began: %d %s", status, code)
	}
	if _, _, err := first.helper(nil, "usage", "-", first.config.Workspace); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("a helper after the release began: %v", err)
	}
	if _, err := first.StartJob("default", "touch late-job", "", time.Minute); err == nil {
		t.Fatal("a job after the release began must be refused")
	}
	if _, err := first.StartExec("default", "touch late-exec", "", time.Minute); err == nil {
		t.Fatal("a shell after the release began must be refused")
	}
	if _, admitted := first.Begin(); admitted {
		t.Fatal("no call is admitted once the release began")
	}
	select {
	case err := <-released:
		t.Fatalf("the release must wait for the admitted call, ended with %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	end()
	if err := <-released; err != nil {
		t.Fatalf("release: %v", err)
	}
	if state := tr.runner.State(); state != StateIdle {
		t.Fatalf("state after the release: %s", state)
	}

	// the next account is bound: the old session still starts nothing, its files are gone
	second := boundSessionOf(t, tr, tr.claim("space-b"))
	if _, _, err := first.helper(nil, "usage", "-", first.config.Workspace); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("a helper of the released session after the next bind: %v", err)
	}
	status, code, _ = api.writeSessionFile(first, "late.txt", strings.NewReader("late"), 4, "", "")
	if status == http.StatusOK {
		t.Fatalf("a write of the released session after the next bind: %d %s", status, code)
	}
	for _, name := range []string{"late.txt", "late-job", "late-exec"} {
		if _, err := os.Lstat(filepath.Join(tr.workspace, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s of the old session in the new workspace: %v", name, err)
		}
	}
	if err := tr.runner.Release(second.ID, "deleted"); err != nil {
		t.Fatal(err)
	}
}

// An admitted call that does not end within the bound takes the runner out of service.
func TestReleaseDrainBoundBreaksTheRunner(t *testing.T) {
	previous := releaseDrainTimeout
	releaseDrainTimeout = 200 * time.Millisecond
	t.Cleanup(func() { releaseDrainTimeout = previous })
	tr := newTestRunner(t, nil)
	session := boundSessionOf(t, tr, tr.claim("space-a"))
	end, _ := session.Begin()
	defer end()
	if err := tr.runner.Release(session.ID, "deleted"); err == nil {
		t.Fatal("the release must fail when an admitted call outlives the bound")
	}
	if state := tr.runner.State(); state != StateBroken {
		t.Fatalf("state: %s", state)
	}
	if status, _ := tr.call("POST", "/v1/sessions", map[string]any{"workspaceKey": "space-b"}); status != http.StatusServiceUnavailable {
		t.Fatalf("a broken runner takes no session: %d", status)
	}
}

// /var/tmp is a wipe directory: a file session A left there is gone before session B binds.
func TestWipeRemovesVarTmpBeforeTheNextSession(t *testing.T) {
	var varTmp string
	tr := newTestRunner(t, func(config *Config) {
		varTmp = filepath.Join(filepath.Dir(config.Workspace), "var-tmp")
		os.Mkdir(varTmp, 0o777)
		os.Chmod(varTmp, 0o1777)
		config.WipeDirs = append(config.WipeDirs, varTmp)
	})
	first := tr.claim("space-a")
	answer := tr.exec(first, map[string]any{"command": "echo secret > " + varTmp + "/left.txt && mkdir -p " + varTmp + "/deep/er && echo x > " + varTmp + "/deep/er/f"})
	if answer["exitCode"].(float64) != 0 {
		t.Fatalf("write: %v", answer)
	}
	if status, answer := tr.call("DELETE", "/v1/sessions/"+first, nil); status != http.StatusOK {
		t.Fatalf("release: %d %v", status, answer)
	}
	if entries, _ := os.ReadDir(varTmp); len(entries) != 0 {
		t.Fatalf("var-tmp not wiped: %d entries", len(entries))
	}
	second := tr.claim("space-b")
	answer = tr.exec(second, map[string]any{"command": "cat " + varTmp + "/left.txt"})
	if answer["exitCode"].(float64) == 0 {
		t.Fatalf("session B reads what A left: %v", answer)
	}
}

func TestDefaultWipeDirsCoverTheWorldWritableDirectories(t *testing.T) {
	t.Setenv("RUNNER_WIPE_DIRS", "")
	os.Unsetenv("RUNNER_WIPE_DIRS")
	config, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	for _, wanted := range []string{"/tmp", "/dev/shm", "/var/tmp", "/run/lock", "/dev/mqueue"} {
		found := false
		for _, directory := range config.WipeDirs {
			found = found || directory == wanted
		}
		if !found {
			t.Fatalf("%s is no wipe directory: %v", wanted, config.WipeDirs)
		}
	}
}

// A session file below a runner-owned directory of a wipe directory is removed and verified (root only: in
// unprivileged mode every entry counts as the session's).
func TestWipeRemovesSessionFilesBelowRetainedDirectories(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root (uid switch)")
	}
	tr := newTestRunner(t, nil)
	retained := filepath.Join(tr.scratch, "kept")
	if err := os.Mkdir(retained, 0o777); err != nil {
		t.Fatal(err)
	}
	os.Chmod(retained, 0o1777)
	session := tr.claim("space-a")
	tr.exec(session, map[string]any{"command": "mkdir -p " + retained + "/inner && echo secret > " + retained + "/inner/leak.txt && echo s > " + retained + "/top.txt"})
	if status, answer := tr.call("DELETE", "/v1/sessions/"+session, nil); status != http.StatusOK {
		t.Fatalf("release: %d %v", status, answer)
	}
	if entries, _ := os.ReadDir(retained); len(entries) != 0 {
		t.Fatalf("session entries below the retained directory: %d", len(entries))
	}
	if _, err := os.Stat(retained); err != nil {
		t.Fatalf("the runner-owned directory stays: %v", err)
	}
}

// A kill or cleanup error, and an error of the IPC listing the verification reads, take the runner out of service.
func TestReleaseFailsClosed(t *testing.T) {
	t.Run("kill error", func(t *testing.T) {
		tr := newTestRunner(t, nil)
		session := tr.claim("space-a")
		tr.runner.killProcesses = func(int) error { return errors.New("kill refused") }
		if status, _ := tr.call("DELETE", "/v1/sessions/"+session, nil); status != http.StatusInternalServerError {
			t.Fatalf("release with a failing kill: %d", status)
		}
		if state := tr.runner.State(); state != StateBroken {
			t.Fatalf("state: %s", state)
		}
	})
	t.Run("cleanup error", func(t *testing.T) {
		tr := newTestRunner(t, func(config *Config) {
			notADirectory := filepath.Join(filepath.Dir(config.Workspace), "not-a-directory")
			os.WriteFile(notADirectory, []byte("x"), 0o644)
			config.WipeDirs = append(config.WipeDirs, notADirectory)
		})
		session := tr.claim("space-a")
		if status, _ := tr.call("DELETE", "/v1/sessions/"+session, nil); status != http.StatusInternalServerError {
			t.Fatalf("release with an unreadable wipe directory: %d", status)
		}
		if state := tr.runner.State(); state != StateBroken {
			t.Fatalf("state: %s", state)
		}
	})
	t.Run("verify error", func(t *testing.T) {
		if os.Geteuid() != 0 {
			t.Skip("needs root (the IPC listing is read in privileged mode only)")
		}
		fake := t.TempDir()
		os.WriteFile(filepath.Join(fake, "shm"), []byte("key shmid perms\n1 2 3\n"), 0o644)
		previous := sysvIPCDirectory
		sysvIPCDirectory = fake
		t.Cleanup(func() { sysvIPCDirectory = previous })
		tr := newTestRunner(t, nil)
		session := tr.claim("space-a")
		if status, _ := tr.call("DELETE", "/v1/sessions/"+session, nil); status != http.StatusInternalServerError {
			t.Fatalf("release with an unreadable IPC listing: %d", status)
		}
		if state := tr.runner.State(); state != StateBroken {
			t.Fatalf("state: %s", state)
		}
	})
}

// SysV IPC objects of a session are removed at release (root, a listing and ipcmk needed).
func TestWipeRemovesSysvIPCObjects(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root (uid switch)")
	}
	if _, err := os.Stat(sysvIPCDirectory); err != nil {
		t.Skip("no SysV IPC listing")
	}
	if _, err := exec.LookPath("ipcmk"); err != nil {
		t.Skip("no ipcmk")
	}
	tr := newTestRunner(t, func(config *Config) { config.SessionSeccomp = false })
	session := tr.claim("space-a")
	uid := boundSessionOf(t, tr, session).UID
	answer := tr.exec(session, map[string]any{"command": "ipcmk -M 4096 && ipcmk -Q && ipcmk -S 1"})
	if answer["exitCode"].(float64) != 0 {
		t.Fatalf("ipcmk: %v", answer)
	}
	if count := countIPCObjectsOf(t, uid); count != 3 {
		t.Fatalf("objects of the session before the release: %d", count)
	}
	if status, answer := tr.call("DELETE", "/v1/sessions/"+session, nil); status != http.StatusOK {
		t.Fatalf("release: %d %v", status, answer)
	}
	if count := countIPCObjectsOf(t, uid); count != 0 {
		t.Fatalf("objects of the session after the release: %d", count)
	}
}

func countIPCObjectsOf(t *testing.T, uid int) int {
	t.Helper()
	objects, err := readSysvIPCObjects(sysvIPCDirectory)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, object := range objects {
		if object.uid == uid || object.cuid == uid {
			count++
		}
	}
	return count
}

func TestReadSysvIPCObjects(t *testing.T) {
	directory := t.TempDir()
	os.WriteFile(filepath.Join(directory, "shm"), []byte("       key      shmid perms                  size  cpid  lpid nattch   uid   gid  cuid  cgid      atime      dtime      ctime                   rss                  swap\n"+
		"         0          5   600                  4096    10     0      0 61000 61000 61000 61000          0          0 1700000000                     0                     0\n"), 0o644)
	os.WriteFile(filepath.Join(directory, "msg"), []byte("       key      msqid perms      cbytes       qnum lspid lrpid   uid   gid  cuid  cgid      stime      rtime      ctime\n"+
		"  12345678          7   644           0          0     0     0     0     0 61001     0          0          0 1700000000\n"), 0o644)
	objects, err := readSysvIPCObjects(directory)
	if err != nil {
		t.Fatal(err)
	}
	if len(objects) != 2 || objects[0].kind != "shm" || objects[0].id != 5 || objects[0].uid != 61000 ||
		objects[1].kind != "msg" || objects[1].id != 7 || objects[1].uid != 0 || objects[1].cuid != 61001 {
		t.Fatalf("objects: %+v", objects)
	}
	if _, err := readSysvIPCObjects(filepath.Join(directory, "missing")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a missing listing: %v", err)
	}
}

// A shell or job process starts through nsenter as the runner's own user and switches to the session uid only after
// it entered the namespaces: a kill of the session uid in that moment misses it. The release kills it directly, and
// no such process starts once the release began.
func TestReleaseKillsSessionProcessesThatHaveNotSwitchedTheirUID(t *testing.T) {
	tr := newTestRunner(t, nil)
	session := boundSessionOf(t, tr, tr.claim("space-a"))
	// no Credential: the process stays the runner's user, as nsenter is before its switch
	unswitched := exec.Command("sleep", "60")
	if err := session.startSessionProcess(unswitched); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() {
		unswitched.Wait()
		close(exited)
	}()
	if err := tr.runner.Release(session.ID, "deleted"); err != nil {
		t.Fatalf("release: %v", err)
	}
	select {
	case <-exited:
	case <-time.After(5 * time.Second):
		unswitched.Process.Kill()
		t.Fatal("a session process that had not switched its uid survived the release")
	}
	if tr.runner.State() != StateIdle {
		t.Fatalf("state after the release: %s", tr.runner.State())
	}
	late := exec.Command("sleep", "60")
	if err := session.startSessionProcess(late); !errors.Is(err, ErrSessionNotFound) {
		if late.Process != nil {
			late.Process.Kill()
		}
		t.Fatalf("a session process after the release: %v", err)
	}
}

// RUNNER_WIPE_DIRS adds directories; the image's world-writable defaults always stay wipe directories.
func TestWipeDirsOverrideKeepsTheDefaults(t *testing.T) {
	t.Setenv("RUNNER_WIPE_DIRS", "/srv/scratch, /tmp")
	config, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	want := append(splitList(DefaultWipeDirs), "/srv/scratch")
	if strings.Join(config.WipeDirs, ",") != strings.Join(want, ",") {
		t.Fatalf("wipe directories %v, want %v", config.WipeDirs, want)
	}
}
