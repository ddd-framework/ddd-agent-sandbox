package main

// Tests of the session namespaces (sandbox.go). The allowlist tests run anywhere. The namespace tests need a root
// runner that may create user namespaces: they run in the image build (where Docker's seccomp may refuse that: then
// they skip) and on gVisor (runner/test/gvisor-namespaces.sh sets RUNNER_TEST_REQUIRE_NAMESPACES=1, so a refusal
// fails). They follow the residue tests W-S1, W-S4, W-S6, W-S7, W-S8 and W-S9 (extra mount) of the plan.

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

const fixtureMountInfo = `22 1 0:20 / / ro,relatime - overlay overlay rw
23 22 0:21 / /proc rw,nosuid,nodev,noexec - proc proc rw
24 22 0:22 / /dev rw,nosuid - tmpfs tmpfs rw
25 24 0:22 /null /dev/null rw,nosuid - tmpfs tmpfs rw
26 22 0:23 / /workspace rw,relatime - ext4 /dev/sda rw
27 22 0:24 / /tmp rw,nosuid,nodev - tmpfs tmpfs rw
28 22 0:20 /etc/hosts /etc/hosts ro,relatime - overlay overlay rw
`

func fixtureRoot(t *testing.T) string {
	root := t.TempDir()
	for _, directory := range []string{"usr", "etc", "var/tmp", "opt", "proc", "sys", "dev", "tmp", "run", "workspace"} {
		os.MkdirAll(filepath.Join(root, directory), 0o755)
	}
	os.Symlink("usr/bin", filepath.Join(root, "bin"))
	return root
}

func fixturePlan(t *testing.T) *sandboxPlan {
	config := Config{Workspace: "/workspace", SessionRoot: "/tmp/.session-root", SessionSocketDir: "/tmp/.session-sockets",
		SessionTmpfsBytes: 1 << 20, SessionTmpfsInodes: 100}
	plan, err := planSandbox(config, fixtureRoot(t), []byte(fixtureMountInfo))
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

// sessionMountInfo writes a mountinfo as the session init would show it for the plan.
func sessionMountInfo(plan *sandboxPlan, change func([]expectedMount) []expectedMount) []byte {
	expected := append([]expectedMount{}, plan.expected...)
	if change != nil {
		expected = change(expected)
	}
	var lines []string
	for index, mount := range expected {
		if mount.Optional {
			continue
		}
		mode := "rw"
		if mount.ReadOnly {
			mode = "ro"
		}
		lines = append(lines, fmt.Sprintf("%d 1 0:%d / %s %s,nosuid - %s none rw", 100+index, index, mount.Point, mode, mount.Type))
	}
	return []byte(strings.Join(lines, "\n") + "\n")
}

func TestSandboxPlanLayoutAndAllowlist(t *testing.T) {
	plan := fixturePlan(t)
	layout := plan.layout
	if strings.Join(layout.ImageDirs, ",") != "etc,opt,usr,var" {
		t.Fatalf("image dirs %v", layout.ImageDirs)
	}
	if layout.ImageLinks["bin"] != "usr/bin" || !layout.VarTmp {
		t.Fatalf("links %v varTmp %v", layout.ImageLinks, layout.VarTmp)
	}
	points := map[string]expectedMount{}
	for _, mount := range plan.expected {
		points[mount.Point] = mount
	}
	for _, point := range []string{"/", "/etc", "/etc/hosts", "/usr", "/run", "/tmp", "/var/tmp", "/workspace", "/proc", "/dev/null", "/dev/mqueue", "/run/runner"} {
		if _, ok := points[point]; !ok {
			t.Fatalf("allowlist misses %s: %v", point, plan.expected)
		}
	}
	if !points["/etc/hosts"].ReadOnly || !points["/usr"].ReadOnly || points["/workspace"].ReadOnly {
		t.Fatalf("read-only flags wrong: %v", plan.expected)
	}
	if points["/workspace"].Type != "ext4" || points["/usr"].Type != "overlay" {
		t.Fatalf("types wrong: %v", plan.expected)
	}
	if _, ok := points["/sys"]; ok {
		t.Fatal("/sys must not be in the session")
	}
	if len(plan.digest) != 64 {
		t.Fatalf("digest %q", plan.digest)
	}
}

func TestSandboxPlanRefusesNestedWorkspace(t *testing.T) {
	config := Config{Workspace: "/srv/workspace", SessionRoot: "/tmp/.session-root"}
	if _, err := planSandbox(config, fixtureRoot(t), []byte(fixtureMountInfo)); err == nil {
		t.Fatal("a workspace below another directory must be refused")
	}
}

func TestSandboxCheckMountsAllowlist(t *testing.T) {
	plan := fixturePlan(t)
	if err := plan.checkMounts(sessionMountInfo(plan, nil)); err != nil {
		t.Fatalf("the planned mounts must pass: %v", err)
	}
	cases := map[string]func([]expectedMount) []expectedMount{
		"unexpected mount": func(mounts []expectedMount) []expectedMount {
			return append(mounts, expectedMount{Point: "/workspace/x", Type: "tmpfs"})
		},
		"writable": func(mounts []expectedMount) []expectedMount {
			for index := range mounts {
				if mounts[index].Point == "/usr" {
					mounts[index].ReadOnly = false
				}
			}
			return mounts
		},
		"has type": func(mounts []expectedMount) []expectedMount {
			for index := range mounts {
				if mounts[index].Point == "/proc" {
					mounts[index].Type = "tmpfs"
				}
			}
			return mounts
		},
		"missing": func(mounts []expectedMount) []expectedMount {
			var kept []expectedMount
			for _, mount := range mounts {
				if mount.Point != "/dev/mqueue" {
					kept = append(kept, mount)
				}
			}
			return kept
		},
		"stacked": func(mounts []expectedMount) []expectedMount {
			return append(mounts, expectedMount{Point: "/tmp", Type: "tmpfs"})
		},
		// a sysfs or cgroupfs anywhere is never in the allowlist
		"unexpected mount /sys": func(mounts []expectedMount) []expectedMount {
			return append(mounts, expectedMount{Point: "/sys", Type: "sysfs", ReadOnly: true})
		},
	}
	for name, change := range cases {
		err := plan.checkMounts(sessionMountInfo(plan, change))
		if err == nil || !strings.Contains(err.Error(), strings.Fields(name)[0]) {
			t.Errorf("%s: expected a refusal naming it, got %v", name, err)
		}
	}
}

// ---------------------------------------------------------------------------------------------------------------------
// Real namespaces

// namespaceTestRunner builds a root runner with session namespaces: a top-level workspace and the test binary in an
// image directory (the session sees neither /tmp of the runner nor the test's temp directories).
func namespaceTestRunner(t *testing.T, adjust func(*Config)) *testRunner {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("needs root (uid switch, namespaces)")
	}
	suffix := strconv.Itoa(os.Getpid()) + "-" + strconv.FormatInt(time.Now().UnixNano()%1e9, 10)
	workspace := "/sbx-test-workspace-" + suffix
	binDirectory := "/opt/sbx-test-bin-" + suffix
	// not t.TempDir(): its parent is 0700, and the namespace root (an unprivileged outer uid) must reach the session
	// root's mount point
	scratch, err := os.MkdirTemp("", "sbx-ns-test-")
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(scratch, 0o755)
	t.Cleanup(func() { os.RemoveAll(scratch) })
	for _, directory := range []string{workspace, binDirectory} {
		if err := os.MkdirAll(directory, 0o777); err != nil {
			t.Skipf("cannot create %s: %v", directory, err)
		}
		os.Chmod(directory, 0o777)
	}
	os.Chmod(binDirectory, 0o755)
	t.Cleanup(func() { os.RemoveAll(workspace); os.RemoveAll(binDirectory) })
	executable := filepath.Join(binDirectory, "sandbox-runner")
	content, _ := os.ReadFile(testExecutable)
	if err := os.WriteFile(executable, content, 0o755); err != nil {
		t.Fatal(err)
	}
	os.Symlink(executable, filepath.Join(binDirectory, "drive"))
	t.Setenv("RUNNER_WORKSPACE", workspace)
	t.Setenv("RUNNER_HOME", "/tmp/home")
	t.Setenv("RUNNER_SESSION_ROOT", filepath.Join(scratch, "root"))
	t.Setenv("RUNNER_SESSION_SOCKET_DIR", filepath.Join(scratch, "sockets"))
	t.Setenv("RUNNER_UID_SPAN", "1")
	t.Setenv("RUNNER_SESSION_TMPFS_BYTES", strconv.Itoa(8<<20))
	t.Setenv("RUNNER_SESSION_TMPFS_INODES", "2000")
	config, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	config.WipeDirs = []string{filepath.Join(scratch, "wipe")}
	os.MkdirAll(config.WipeDirs[0], 0o777)
	config.KillGrace = time.Second
	config.DriveFuse = false
	config.Path = binDirectory + ":" + config.Path
	if adjust != nil {
		adjust(&config)
	}
	os.Chmod(scratch, 0o755)
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	runner := NewRunner(config, executable, true, logger)
	if err := runner.setUpSessionNamespaces(); err != nil {
		if os.Getenv("RUNNER_TEST_REQUIRE_NAMESPACES") == "1" {
			t.Fatalf("session namespaces unavailable: %v", err)
		}
		t.Skipf("session namespaces unavailable here (Docker's seccomp refuses user namespaces): %v", err)
	}
	server := httptest.NewServer((&API{runner: runner}).Handler())
	t.Cleanup(server.Close)
	return &testRunner{t: t, runner: runner, server: server, workspace: workspace, scratch: scratch}
}

// residue is the test binary's `__residue leave|hold|check` mode: run inside a session by its shell.
func residue(arguments []string) {
	switch arguments[0] {
	case "leave":
		for _, path := range []string{"/tmp/left", "/var/tmp/left", "/dev/shm/left", "/run/lock/left", "/tmp/home-left"} {
			os.WriteFile(path, []byte("secret-of-a"), 0o666)
		}
		unix.Syscall(unix.SYS_SHMGET, 4242, 4096, unix.IPC_CREAT|0o666)
		unix.Syscall(unix.SYS_MSGGET, 4243, unix.IPC_CREAT|0o666, 0)
		unix.Syscall(unix.SYS_SEMGET, 4244, 1, unix.IPC_CREAT|0o666)
		name := []byte("residueq\x00")
		unix.Syscall6(unix.SYS_MQ_OPEN, uintptr(unsafe.Pointer(&name[0])), uintptr(os.O_CREATE|os.O_RDWR), 0o666, 0, 0, 0)
		holder := exec.Command(os.Args[0], "__residue", "hold")
		holder.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		ready, _ := holder.StdoutPipe()
		holder.Start()
		buffer := make([]byte, 2)
		io.ReadFull(ready, buffer)
		fmt.Println("left")
	case "hold":
		abstract, err1 := net.Listen("unix", "@sbx-residue")
		tcp, err2 := net.Listen("tcp", "127.0.0.1:47811")
		if err1 != nil || err2 != nil {
			fmt.Println("no")
			os.Exit(1)
		}
		_, _ = abstract, tcp
		fmt.Println("ok")
		os.Stdout.Close()
		time.Sleep(time.Hour)
	case "check":
		report := map[string]any{"uid": os.Getuid()}
		for _, directory := range []string{"/tmp", "/var/tmp", "/dev/shm", "/run/lock", "/dev/mqueue"} {
			entries, err := os.ReadDir(directory)
			var names []string
			for _, entry := range entries {
				if entry.Name() != "home" {
					names = append(names, entry.Name())
				}
			}
			report[directory] = names
			if err != nil {
				report[directory+"Error"] = err.Error()
			}
		}
		counts, err := countSysvIPCObjects()
		report["sysv"] = counts.total()
		if err != nil {
			report["sysvError"] = err.Error()
		}
		_, err = net.DialTimeout("unix", "@sbx-residue", time.Second)
		report["abstract"] = err != nil
		_, err = net.DialTimeout("tcp", "127.0.0.1:47811", time.Second)
		report["tcp"] = err != nil
		processes, _ := os.ReadDir("/proc")
		count := 0
		for _, entry := range processes {
			if _, err := strconv.Atoi(entry.Name()); err == nil {
				count++
			}
		}
		report["processes"] = count
		host, _ := os.Hostname()
		report["hostname"] = host
		interfaces, _ := net.Interfaces()
		report["interfaces"] = len(interfaces)
		encoded, _ := json.Marshal(report)
		fmt.Println(string(encoded))
	}
}

func execStdout(tr *testRunner, session, command string) string {
	tr.t.Helper()
	answer := tr.exec(session, map[string]any{"command": command, "timeoutSeconds": 30})
	if status, _ := answer["status"].(string); status != ExecOK {
		tr.t.Fatalf("exec %q: %v", command, answer)
	}
	return strings.TrimSpace(stdoutHead(answer))
}

// TestWS1SessionNamespacesLeaveNoResidue: a session leaves files in every writable place, SysV objects of each kind,
// a POSIX queue, a background process with an abstract socket and a loopback listener; the next session (the same
// uid: span 1) finds none of it, sees only its own processes, its own hostname and loopback only.
func TestWS1SessionNamespacesLeaveNoResidue(t *testing.T) {
	tr := namespaceTestRunner(t, nil)
	first := tr.claim("tenant-a-key")
	sessionA, _ := tr.runner.Session(first)
	if sessionA.sandbox == nil {
		t.Fatal("the session has no namespaces")
	}
	if got := execStdout(tr, first, "sandbox-runner __residue leave"); got != "left" {
		t.Fatalf("leave: %q", got)
	}
	var before map[string]any
	json.Unmarshal([]byte(execStdout(tr, first, "sandbox-runner __residue check")), &before)
	if before["sysv"].(float64) != 3 || before["abstract"] == true || before["tcp"] == true {
		t.Fatalf("the residue was not made inside: %v", before)
	}
	// from the runner's side the session's sockets and objects are not there
	if _, err := net.DialTimeout("tcp", "127.0.0.1:47811", time.Second); err == nil {
		t.Fatal("the session's loopback listener is reachable from the runner")
	}
	if counts, err := countSysvIPCObjects(); err != nil || counts.total() != 0 {
		t.Fatalf("the runner's IPC namespace holds the session's objects: %v %v", counts, err)
	}
	if status, answer := tr.call("DELETE", "/v1/sessions/"+first, nil); status != http.StatusOK {
		t.Fatalf("release: %d %v", status, answer)
	}
	if state := tr.runner.State(); state != StateIdle {
		t.Fatalf("runner %s after the release", state)
	}
	second := tr.claim("tenant-b-key")
	sessionB, _ := tr.runner.Session(second)
	if sessionB.UID != sessionA.UID {
		t.Fatalf("span 1 must reuse the uid: %d vs %d", sessionA.UID, sessionB.UID)
	}
	var after map[string]any
	json.Unmarshal([]byte(execStdout(tr, second, "sandbox-runner __residue check")), &after)
	for _, directory := range []string{"/tmp", "/var/tmp", "/dev/shm", "/run/lock", "/dev/mqueue"} {
		if after[directory] != nil {
			t.Errorf("%s holds %v for the next session", directory, after[directory])
		}
	}
	if after["sysv"].(float64) != 0 || after["abstract"] != true || after["tcp"] != true {
		t.Errorf("residue reachable: %v", after)
	}
	if after["hostname"] != "sandbox" || after["interfaces"].(float64) != 1 {
		t.Errorf("namespace view wrong: %v", after)
	}
	// init, bash, the check (and possibly the nsenter child) only: no process of the first session
	if after["processes"].(float64) > 4 {
		t.Errorf("%v processes visible", after["processes"])
	}
	if out := execStdout(tr, second, "ls -A /workspace; env | grep -c secret-of-a || true"); out != "0" {
		t.Errorf("workspace or env not clean: %q", out)
	}
	tr.call("DELETE", "/v1/sessions/"+second, nil)
}

// TestWS4UIDWrapAlternatingSessions: five sessions in a row on one uid, each leaving residue; each next one finds none.
func TestWS4UIDWrapAlternatingSessions(t *testing.T) {
	tr := namespaceTestRunner(t, nil)
	for round := 0; round < 5; round++ {
		session := tr.claim("key-" + strconv.Itoa(round))
		var report map[string]any
		json.Unmarshal([]byte(execStdout(tr, session, "sandbox-runner __residue check")), &report)
		if report["sysv"].(float64) != 0 || report["/tmp"] != nil || report["abstract"] != true {
			t.Fatalf("round %d found residue: %v", round, report)
		}
		execStdout(tr, session, "sandbox-runner __residue leave")
		if status, answer := tr.call("DELETE", "/v1/sessions/"+session, nil); status != http.StatusOK {
			t.Fatalf("round %d release: %d %v", round, status, answer)
		}
	}
}

// TestWS9ExtraMountBreaksRunner: a mount the allowlist does not name (made from outside, as a compromised step would)
// fails the release; the runner takes no further session.
func TestWS9ExtraMountBreaksRunner(t *testing.T) {
	tr := namespaceTestRunner(t, nil)
	id := tr.claim("key")
	session, _ := tr.runner.Session(id)
	prefix := "/proc/" + strconv.Itoa(session.sandbox.initPID) + "/ns/"
	mount := exec.Command(tr.runner.config.NsenterPath, "--user="+prefix+"user", "--mount="+prefix+"mnt", "--",
		"mount", "-t", "tmpfs", "tmpfs", tr.workspace)
	if output, err := mount.CombinedOutput(); err != nil {
		t.Fatalf("extra mount: %v %s", err, output)
	}
	tr.call("DELETE", "/v1/sessions/"+id, nil)
	if state := tr.runner.State(); state != StateBroken {
		t.Fatalf("runner %s after an extra mount, expected broken", state)
	}
	if status, _ := tr.call("POST", "/v1/sessions", map[string]any{"workspaceKey": "next"}); status == http.StatusCreated {
		t.Fatal("a broken runner took a session")
	}
}

// TestWS7SurvivorBreaksRunner: a process that keeps one of the session's namespaces past the teardown (here outside
// its PID namespace, in its network namespace) fails the release.
func TestWS7SurvivorBreaksRunner(t *testing.T) {
	tr := namespaceTestRunner(t, nil)
	previous := sessionTeardownTimeout
	sessionTeardownTimeout = time.Second
	t.Cleanup(func() { sessionTeardownTimeout = previous })
	id := tr.claim("key")
	session, _ := tr.runner.Session(id)
	prefix := "/proc/" + strconv.Itoa(session.sandbox.initPID) + "/ns/"
	survivor := exec.Command(tr.runner.config.NsenterPath, "--user="+prefix+"user", "--net="+prefix+"net", "--", "sleep", "30")
	if err := survivor.Start(); err != nil {
		t.Fatal(err)
	}
	// wait until it is inside
	for attempt := 0; attempt < 200 && namespaceInode(strconv.Itoa(survivor.Process.Pid), "net") != session.sandbox.inodes["net"]; attempt++ {
		time.Sleep(10 * time.Millisecond)
	}
	t.Cleanup(func() { survivor.Process.Kill(); survivor.Wait() })
	tr.call("DELETE", "/v1/sessions/"+id, nil)
	if state := tr.runner.State(); state != StateBroken {
		t.Fatalf("runner %s with a survivor in the session's network namespace, expected broken", state)
	}
}

// TestWS6ProbeFindingBreaksRunner: residue the probe finds (a file in the workspace that the wipe could not reach,
// simulated by a failing wipe hook is covered elsewhere; here a SysV object in the probe's view cannot exist, so the
// probe is fed a workspace entry after the wipe) fails the release.
func TestWS6ProbeFindingBreaksRunner(t *testing.T) {
	tr := namespaceTestRunner(t, nil)
	if err := tr.runner.probe([]int{tr.runner.config.ProbeUID}); err != nil {
		t.Fatalf("a clean probe failed: %v", err)
	}
	os.WriteFile(filepath.Join(tr.workspace, "left-after-wipe"), []byte("x"), 0o644)
	err := tr.runner.probe([]int{tr.runner.config.ProbeUID})
	if err == nil || !strings.Contains(err.Error(), "left-after-wipe") {
		t.Fatalf("the probe must find the entry: %v", err)
	}
}

// TestWS8FusePerBind: a session reads a mount file through the placeholder FUSE; the next session gets a new holder
// process in its own namespaces and sees none of the first session's mounts.
func TestWS8FusePerBind(t *testing.T) {
	tr := namespaceTestRunner(t, func(config *Config) {
		config.DriveFuse = true
		config.DriveStateDir = filepath.Join(filepath.Dir(config.SessionRoot), "drive-state")
		config.DriveSocket = filepath.Join(filepath.Dir(config.SessionRoot), "drive.sock")
		config.DriveThresholdBytes = 1 << 10
	})
	first, answer := tr.claimDrive(driveClaimBody())
	if len(answer["drive"].(map[string]any)["needBlobs"].([]any)) != 3 {
		t.Fatalf("claim answer: %v", answer)
	}
	for _, content := range []string{"alpha\n", "print(1)\n", "read me\n"} {
		tr.putBlob(first, content)
	}
	if status, materialized := tr.call("POST", "/v1/sessions/"+first+"/drive/materialize", map[string]any{"items": []any{}}); status != http.StatusOK {
		t.Fatalf("materialize: %d %v", status, materialized)
	}
	_, driveStatus := tr.call("GET", "/v1/sessions/"+first+"/drive/status", nil)
	if filesystem, _ := driveStatus["mountFilesystem"].(string); filesystem != "fuse" {
		if os.Getenv("RUNNER_TEST_REQUIRE_NAMESPACES") == "1" {
			t.Fatalf("the placeholder FUSE did not mount in the session: %v", driveStatus["mountFilesystem"])
		}
		t.Skipf("no FUSE here: %v", driveStatus["mountFilesystem"])
	}
	if got := tr.shellOut(first, "cat drivespaces/library/readme.md"); got != "read me" {
		t.Fatalf("read through FUSE: %q", got)
	}
	sessionA, _ := tr.runner.Session(first)
	holderA := sessionA.fuse.holderPID
	if status, answer := tr.call("DELETE", "/v1/sessions/"+first, nil); status != http.StatusOK {
		t.Fatalf("release: %d %v", status, answer)
	}
	if err := syscall.Kill(holderA, 0); err == nil {
		t.Fatalf("the holder %d of the first session survived its release", holderA)
	}
	body := driveClaimBody()
	body["mounts"] = []map[string]any{}
	second, _ := tr.claimDrive(body)
	if got := tr.shellOut(second, "ls -A drivespaces 2>/dev/null | wc -l; cat drivespaces/library/readme.md 2>&1 >/dev/null | wc -l"); got != "0\n1" {
		t.Fatalf("the next session sees mounts of the first: %q", got)
	}
	if sessionB, _ := tr.runner.Session(second); sessionB.fuse != nil && sessionB.fuse.holderPID == holderA {
		t.Fatal("the next session uses the holder of the first")
	}
	tr.call("DELETE", "/v1/sessions/"+second, nil)
}

// A restart with leftovers (a crash with a bound session, a broken release, the liveness restart): the start wipes
// before the start check, so the probe finds an empty workspace and the runner starts with its namespaces.
func TestStartUpWipesBeforeTheStartCheck(t *testing.T) {
	tr := namespaceTestRunner(t, nil)
	os.WriteFile(filepath.Join(tr.workspace, "left-by-the-last-process"), []byte("secret-of-a"), 0o666)
	os.MkdirAll(filepath.Join(tr.workspace, "work", "deep"), 0o777)
	os.WriteFile(filepath.Join(tr.workspace, "work", "deep", "file"), []byte("x"), 0o666)
	tr.runner.sandboxPlan = nil
	wipeErr, err := tr.runner.startUp()
	if wipeErr != nil || err != nil {
		t.Fatalf("a restart with a populated workspace must start: wipe %v, start %v", wipeErr, err)
	}
	if tr.runner.sandboxPlan == nil || !tr.runner.measurement.SessionNamespaces {
		t.Fatal("the start check did not run after the wipe")
	}
	entries, _ := os.ReadDir(tr.workspace)
	for _, entry := range entries {
		if entry.Name() != lostAndFound {
			t.Fatalf("the workspace still holds %s", entry.Name())
		}
	}
}

// The release's survivor check fails closed: only a process that is gone is passed over; a process whose namespaces
// cannot be read (another uid) is reported (the teardown waits for it and fails at its bound); any other read error or
// an unlistable /proc is an error (the release then leaves the runner broken).
func TestSandboxSurvivorsFailClosed(t *testing.T) {
	sandbox := &sessionSandbox{inodes: map[string]uint64{"net": 1 << 40}}
	previousStat, previousRead, previousExited := statNamespace, readProcDirectory, processExited
	t.Cleanup(func() { statNamespace, readProcDirectory, processExited = previousStat, previousRead, previousExited })
	processExited = func(string) bool { return false }
	statNamespace = func(path string, stat *syscall.Stat_t) error { return syscall.ENOENT }
	if survivors, unreadable, err := sandbox.survivors(); err != nil || len(survivors) != 0 || len(unreadable) != 0 {
		t.Fatalf("gone processes: %v %v %v", survivors, unreadable, err)
	}
	statNamespace = func(path string, stat *syscall.Stat_t) error { return syscall.EACCES }
	if _, unreadable, err := sandbox.survivors(); err != nil || len(unreadable) == 0 {
		t.Fatalf("an unreadable namespace entry must be reported: %v %v", unreadable, err)
	}
	// a zombie's entries are unreadable under gVisor: it holds no namespace and is passed over
	processExited = func(string) bool { return true }
	if _, unreadable, err := sandbox.survivors(); err != nil || len(unreadable) != 0 {
		t.Fatalf("a zombie must be passed over: %v %v", unreadable, err)
	}
	processExited = func(string) bool { return false }
	statNamespace = func(path string, stat *syscall.Stat_t) error { return syscall.EIO }
	if _, _, err := sandbox.survivors(); err == nil {
		t.Fatal("a namespace entry that cannot be read counted as no survivor")
	}
	statNamespace = previousStat
	readProcDirectory = func(string) ([]os.DirEntry, error) { return nil, syscall.EIO }
	if _, _, err := sandbox.survivors(); err == nil {
		t.Fatal("an unlistable /proc counted as no survivor")
	}
}
