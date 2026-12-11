package main

// Session namespaces (README "Session isolation"; plan 4.3.1 b–d). Every session of a privileged runner lives in a
// namespace set of its own: user, mount, PID, IPC, UTS and network. The runner (the core) starts a small init in it
// that builds the session's view of the file system and then only reaps:
//
//   - a new root (a tmpfs) with the image's top-level directories bound read-only, the workspace bound read-write
//     (nosuid, nodev), one tmpfs per session for /tmp, /var/tmp, /dev/shm and /run (their sum is bounded by its size
//     and inode limit), a new /proc for the new PID namespace, a /dev with null, zero, full, random, urandom, tty, a
//     new devpts instance, mqueue of the new IPC namespace (and fuse when the drive's placeholder file system is on),
//     the runner's socket directory at /run/runner; no /sys, no cgroupfs;
//   - a network namespace with loopback only: the runner's listeners, other sessions' sockets and the pod's
//     connections are out of reach;
//   - the namespace root is the unprivileged outer uid RUNNER_FUSE_HOLDER_UID; only it and the session uid are
//     mapped. gVisor implements no cgroup namespace (measured): none is made, and no cgroupfs is mounted.
//
// Every session process (shell, job, helper) enters the set through `nsenter` and `setpriv` (uid and gid of the
// session, no supplementary groups, an empty bounding set, no_new_privs), then the helper applies the session's
// seccomp filter. The release kills the init: the kernel ends every process of the PID namespace, and the tmpfs, the
// IPC objects, the sockets and the mounts end with the last process of the set. The core checks that no process is
// left in any of the set's namespaces, and a probe in a fresh set, as the uids that come next, finds nothing.
//
// At claim and at release the core compares the init's mounts, descriptors and namespaces with a fixed allowlist;
// any difference fails the claim or the release (the runner leaves service).

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	sessionInitArgument   = "__session-init"
	sessionReaperArgument = "__session-reaper"
	// sessionRunDir and its parts: the session tmpfs is mounted at /run; /tmp, /var/tmp and /dev/shm are directories of
	// it, bind-mounted, so one size and inode limit bounds them all
	sessionRunDir     = "/run"
	sessionTmpPart    = ".tmp"
	sessionVarTmpPart = ".var-tmp"
	sessionShmPart    = ".shm"
	sessionLockPart   = "lock"
	// sessionSocketDir: where the runner's socket directory appears inside the session (the drive CLI's socket)
	sessionSocketDir = "/run/runner"
)

// sessionTeardownTimeout bounds how long the release waits until no process is left in the session's namespaces (a
// variable for the tests).
var sessionTeardownTimeout = 15 * time.Second

// sessionNamespaceKinds are the namespaces a session gets (cgroup is not implemented by gVisor).
var sessionNamespaceKinds = []string{"user", "mnt", "pid", "ipc", "uts", "net"}

// sessionDevices are the device nodes bound into the session's /dev.
var sessionDevices = []string{"null", "zero", "full", "random", "urandom", "tty"}

// imageRootSkipped are the top-level entries of the image that the session never sees (they are replaced or empty).
var imageRootSkipped = map[string]bool{"proc": true, "sys": true, "dev": true, "tmp": true, "run": true,
	"lost+found": true}

// sandboxLayout is what the init builds; the core computes it once at start and passes it as the init's argument.
type sandboxLayout struct {
	// Root: an empty directory of the core's mount namespace where the init mounts the new root
	Root string `json:"root"`
	// ImageDirs: top-level directories of the image, bound read-only; ImageLinks: top-level symlinks (name → target)
	ImageDirs  []string          `json:"imageDirs"`
	ImageLinks map[string]string `json:"imageLinks,omitempty"`
	// VarTmp: /var/tmp exists in the image and gets the session's tmp directory
	VarTmp      bool   `json:"varTmp"`
	Workspace   string `json:"workspace"`
	TmpfsBytes  int64  `json:"tmpfsBytes"`
	TmpfsInodes int64  `json:"tmpfsInodes"`
	// SocketDir: the core's directory bound at /run/runner ("" = none)
	SocketDir string `json:"socketDir,omitempty"`
	// Fuse: /dev/fuse is bound (the drive's placeholder file system mounts inside the session)
	Fuse bool `json:"fuse"`
	// Executable: the runner's binary (visible inside: an image directory); the init continues as its reaper mode
	Executable string `json:"executable"`
}

// expectedMount is one entry of the allowlist: a mount point inside the session, its type and whether it is read-only.
// Optional entries may be missing (the drive's placeholder file system is mounted later).
type expectedMount struct {
	Point    string `json:"point"`
	Type     string `json:"type"`
	ReadOnly bool   `json:"readOnly"`
	Optional bool   `json:"optional,omitempty"`
}

// sandboxPlan is the layout plus its allowlist, computed once at the runner's start.
type sandboxPlan struct {
	layout   sandboxLayout
	expected []expectedMount
	// digest: sha256 of the layout and the allowlist (reported in the measurement)
	digest string
}

// mountInfoEntry is one line of /proc/<pid>/mountinfo.
type mountInfoEntry struct {
	point   string
	root    string
	options []string
	fsType  string
	source  string
}

func (entry mountInfoEntry) readOnly() bool {
	return slices.Contains(entry.options, "ro")
}

// parseMountInfoEntries parses a mountinfo file.
func parseMountInfoEntries(data []byte) []mountInfoEntry {
	var entries []mountInfoEntry
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		fields := strings.Fields(line)
		separator := slices.Index(fields, "-")
		if separator < 6 || len(fields) < separator+3 {
			continue
		}
		entries = append(entries, mountInfoEntry{root: unescapeMountPath(fields[3]), point: unescapeMountPath(fields[4]),
			options: strings.Split(fields[5], ","), fsType: fields[separator+1], source: fields[separator+2]})
	}
	return entries
}

// mountOf answers the mount entry that holds path (the longest mount point that is path or a parent of it; the last
// one wins when mounts are stacked).
func mountOf(entries []mountInfoEntry, path string) (mountInfoEntry, bool) {
	var best mountInfoEntry
	found := false
	for _, entry := range entries {
		if entry.point == path || entry.point == "/" || strings.HasPrefix(path, entry.point+"/") {
			if !found || len(entry.point) >= len(best.point) {
				best, found = entry, true
			}
		}
	}
	return best, found
}

// planSandbox computes the layout and the allowlist from the core's own view of the image (its root and mountinfo).
func planSandbox(config Config, root string, mountInfo []byte) (*sandboxPlan, error) {
	workspace := filepath.Clean(config.Workspace)
	if filepath.Dir(workspace) != "/" {
		return nil, fmt.Errorf("session namespaces need the workspace at a top-level directory (it is %s)", workspace)
	}
	layout := sandboxLayout{Root: config.SessionRoot, ImageLinks: map[string]string{}, Workspace: workspace,
		TmpfsBytes: config.SessionTmpfsBytes, TmpfsInodes: config.SessionTmpfsInodes, SocketDir: config.SessionSocketDir,
		Fuse: config.DriveFuse}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, fmt.Errorf("read the image root: %w", err)
	}
	ownRoot := strings.Split(strings.TrimPrefix(filepath.Clean(config.SessionRoot), "/"), "/")[0]
	for _, entry := range entries {
		name := entry.Name()
		if imageRootSkipped[name] || "/"+name == workspace || name == ownRoot {
			continue
		}
		info, err := os.Lstat(filepath.Join(root, name))
		if err != nil {
			return nil, fmt.Errorf("inspect /%s: %w", name, err)
		}
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(filepath.Join(root, name))
			if err != nil {
				return nil, fmt.Errorf("read the link /%s: %w", name, err)
			}
			layout.ImageLinks[name] = target
		case info.IsDir():
			layout.ImageDirs = append(layout.ImageDirs, name)
		}
	}
	sort.Strings(layout.ImageDirs)
	if info, err := os.Stat(filepath.Join(root, "var", "tmp")); err == nil && info.IsDir() && slices.Contains(layout.ImageDirs, "var") {
		layout.VarTmp = true
	}
	mounts := parseMountInfoEntries(mountInfo)
	typeOf := func(path string) string {
		if entry, ok := mountOf(mounts, path); ok {
			return entry.fsType
		}
		return ""
	}
	expected := []expectedMount{{Point: "/", Type: "tmpfs", ReadOnly: true}}
	for _, name := range layout.ImageDirs {
		point := "/" + name
		expected = append(expected, expectedMount{Point: point, Type: typeOf(point), ReadOnly: true})
		// the core's mounts below an image directory come along (recursive bind) and are made read-only too
		for _, entry := range mounts {
			if strings.HasPrefix(entry.point, point+"/") && !strings.HasPrefix(entry.point, workspace+"/") {
				expected = append(expected, expectedMount{Point: entry.point, Type: entry.fsType, ReadOnly: true})
			}
		}
	}
	expected = append(expected,
		expectedMount{Point: sessionRunDir, Type: "tmpfs"},
		expectedMount{Point: "/tmp", Type: "tmpfs"},
		expectedMount{Point: workspace, Type: typeOf(workspace)},
		expectedMount{Point: "/proc", Type: "proc"},
		expectedMount{Point: "/dev", Type: "tmpfs"},
		expectedMount{Point: "/dev/pts", Type: "devpts"},
		expectedMount{Point: "/dev/mqueue", Type: "mqueue"},
		expectedMount{Point: "/dev/shm", Type: "tmpfs"},
		// the drive's placeholder file system, mounted inside the session once the drive has mounts
		expectedMount{Point: workspace + "/" + DriveSpacesDir, Type: "fuse", ReadOnly: true, Optional: true},
	)
	if layout.VarTmp {
		expected = append(expected, expectedMount{Point: "/var/tmp", Type: "tmpfs"})
	}
	for _, device := range sessionDevices {
		expected = append(expected, expectedMount{Point: "/dev/" + device, Type: typeOf("/dev/" + device)})
	}
	if layout.Fuse {
		expected = append(expected, expectedMount{Point: "/dev/fuse", Type: typeOf("/dev/fuse")})
	}
	if layout.SocketDir != "" {
		expected = append(expected, expectedMount{Point: sessionSocketDir, Type: typeOf(layout.SocketDir)})
	}
	sort.Slice(expected, func(left, right int) bool { return expected[left].Point < expected[right].Point })
	encoded, _ := json.Marshal(struct {
		Layout   sandboxLayout   `json:"layout"`
		Expected []expectedMount `json:"expected"`
	}{layout, expected})
	sum := sha256.Sum256(encoded)
	return &sandboxPlan{layout: layout, expected: expected, digest: hex.EncodeToString(sum[:])}, nil
}

// checkMounts compares the mounts of a session (its init's mountinfo, relative to the session's root) with the
// allowlist: every expected mount present once with its type and read-only flag, nothing else.
func (plan *sandboxPlan) checkMounts(mountInfo []byte) error {
	seen := map[string]int{}
	byPoint := map[string]expectedMount{}
	for _, expected := range plan.expected {
		byPoint[expected.Point] = expected
	}
	var problems []string
	for _, entry := range parseMountInfoEntries(mountInfo) {
		seen[entry.point]++
		expected, known := byPoint[entry.point]
		switch {
		case !known:
			problems = append(problems, "unexpected mount "+entry.point+" ("+entry.fsType+")")
		case seen[entry.point] > 1:
			problems = append(problems, "mount "+entry.point+" stacked")
		case expected.Type != "" && expected.Type != entry.fsType:
			problems = append(problems, "mount "+entry.point+" has type "+entry.fsType+", expected "+expected.Type)
		case expected.ReadOnly && !entry.readOnly():
			problems = append(problems, "mount "+entry.point+" is writable")
		}
	}
	for _, expected := range plan.expected {
		if seen[expected.Point] == 0 && !expected.Optional {
			problems = append(problems, "mount "+expected.Point+" missing")
		}
	}
	if len(problems) > 0 {
		sort.Strings(problems)
		return fmt.Errorf("session mounts differ from the allowlist: %s", strings.Join(problems, "; "))
	}
	return nil
}

// sessionSandbox is the namespace set of one session (or of one probe).
type sessionSandbox struct {
	initPID int
	command *exec.Cmd
	exited  chan struct{}
	// inodes: namespace kind → inode of the set (taken at start, used to find survivors after the release)
	inodes map[string]uint64
	uid    int
}

// namespaceInode answers the inode of a namespace of a process (0 when it cannot be read, e.g. the process is gone).
func namespaceInode(pid string, kind string) uint64 {
	inode, _ := readNamespaceInode(pid, kind)
	return inode
}

// readNamespaceInode answers the inode of a namespace of a process; gone: the process does not exist (any more), the
// only answer a release check may pass over. Every other error is an error.
func readNamespaceInode(pid string, kind string) (inode uint64, err error) {
	var stat syscall.Stat_t
	if err := statNamespace("/proc/"+pid+"/ns/"+kind, &stat); err != nil {
		if errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ESRCH) {
			return 0, errProcessGone
		}
		return 0, fmt.Errorf("read the %s namespace of process %s: %w", kind, pid, err)
	}
	return stat.Ino, nil
}

// processExited: /proc/<pid>/stat (world-readable) says the process is a zombie or dead, or it is gone (a variable
// for the tests).
var processExited = func(pid string) bool {
	stat, err := os.ReadFile("/proc/" + pid + "/stat")
	if err != nil {
		return errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ESRCH)
	}
	// "pid (comm) S …": the state follows the last ')'
	if end := strings.LastIndexByte(string(stat), ')'); end >= 0 && end+2 < len(stat) {
		state := stat[end+2]
		return state == 'Z' || state == 'X'
	}
	return false
}

// describeProcess: name, state and uids of a process from its world-readable status (for an error message).
func describeProcess(pid int) string {
	status, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
	if err != nil {
		return strconv.Itoa(pid) + " (gone)"
	}
	var parts []string
	for _, line := range strings.Split(string(status), "\n") {
		for _, field := range []string{"Name:", "State:", "Uid:", "NSpid:"} {
			if strings.HasPrefix(line, field) {
				parts = append(parts, strings.Join(strings.Fields(line), " "))
			}
		}
	}
	return strconv.Itoa(pid) + " (" + strings.Join(parts, "; ") + ")"
}

// errProcessGone: the process of a /proc entry no longer exists.
var errProcessGone = errors.New("the process is gone")

// statNamespace and readProcDirectory are variables for the tests (an unreadable entry must fail a release check).
var (
	statNamespace     = syscall.Stat
	readProcDirectory = os.ReadDir
)

// startSandbox starts the init of a new namespace set for uid and waits until it built the session's file system.
func (runner *Runner) startSandbox(uid int) (*sessionSandbox, error) {
	plan := runner.sandboxPlan
	if plan == nil {
		return nil, fmt.Errorf("session namespaces are not set up")
	}
	layout := plan.layout
	layout.Executable = runner.executable
	argument, _ := json.Marshal(layout)
	resultReader, resultWriter, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer resultReader.Close()
	command := exec.Command(runner.executable, sessionInitArgument, string(argument))
	command.Env = []string{"PATH=" + runner.config.Path}
	command.ExtraFiles = []*os.File{resultWriter}
	mapping := []syscall.SysProcIDMap{{ContainerID: 0, HostID: runner.config.FuseHolderUID, Size: 1}}
	if uid != runner.config.FuseHolderUID && uid != 0 {
		mapping = append(mapping, syscall.SysProcIDMap{ContainerID: uid, HostID: uid, Size: 1})
	}
	command.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags: syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS | syscall.CLONE_NEWPID | syscall.CLONE_NEWIPC |
			syscall.CLONE_NEWUTS | syscall.CLONE_NEWNET,
		UidMappings: mapping, GidMappings: mapping, GidMappingsEnableSetgroups: true,
		Credential: &syscall.Credential{Uid: 0, Gid: 0, Groups: []uint32{}},
	}
	// the start runs on a locked OS thread: a thread that ends while the clone is in flight would not take the
	// child along, but the uid and gid maps are written by this thread
	runtime.LockOSThread()
	startErr := command.Start()
	runtime.UnlockOSThread()
	resultWriter.Close()
	if startErr != nil {
		return nil, fmt.Errorf("start the session init: %w", startErr)
	}
	sandbox := &sessionSandbox{initPID: command.Process.Pid, command: command, exited: make(chan struct{}),
		inodes: map[string]uint64{}, uid: uid}
	go func() {
		command.Wait()
		close(sandbox.exited)
	}()
	resultReader.SetReadDeadline(time.Now().Add(30 * time.Second))
	answer, readErr := io.ReadAll(io.LimitReader(resultReader, 4096))
	if readErr != nil || string(answer) != "ok" {
		sandbox.kill()
		reason := strings.TrimPrefix(string(answer), "err ")
		if reason == "" && readErr != nil {
			reason = readErr.Error()
		}
		if reason == "" {
			reason = "the init ended before it was ready"
		}
		return nil, fmt.Errorf("session init: %s", reason)
	}
	pid := strconv.Itoa(sandbox.initPID)
	for _, kind := range sessionNamespaceKinds {
		sandbox.inodes[kind] = namespaceInode(pid, kind)
	}
	if err := runner.checkSandbox(sandbox); err != nil {
		sandbox.kill()
		return nil, err
	}
	return sandbox, nil
}

// checkSandbox compares the init's mounts, descriptors and namespaces with the allowlist.
func (runner *Runner) checkSandbox(sandbox *sessionSandbox) error {
	pid := strconv.Itoa(sandbox.initPID)
	mountInfo, err := os.ReadFile("/proc/" + pid + "/mountinfo")
	if err != nil {
		return fmt.Errorf("read the session's mounts: %w", err)
	}
	if err := runner.sandboxPlan.checkMounts(mountInfo); err != nil {
		return err
	}
	descriptors, err := runner.readInitDescriptors(pid)
	if err != nil {
		return fmt.Errorf("read the session init's descriptors: %w", err)
	}
	for _, descriptor := range descriptors {
		// 0–2 are /dev/null; the Go runtime's own poller (epoll and its wake-up eventfd) is made by the reaper itself
		// and reaches nothing; any other descriptor (an inherited file, pipe or socket) fails
		if number, err := strconv.Atoi(descriptor.Number); err != nil || number > 2 &&
			descriptor.Target != "anon_inode:[eventpoll]" && descriptor.Target != "anon_inode:[eventfd]" {
			return fmt.Errorf("the session init holds descriptor %s (%s)", descriptor.Number, descriptor.Target)
		}
	}
	for _, kind := range sessionNamespaceKinds {
		own := namespaceInode("self", kind)
		inode := namespaceInode(pid, kind)
		if inode == 0 || own == 0 {
			return fmt.Errorf("the %s namespace of the session cannot be read", kind)
		}
		if inode == own {
			return fmt.Errorf("the session shares the runner's %s namespace", kind)
		}
		if sandbox.inodes[kind] != 0 && sandbox.inodes[kind] != inode {
			return fmt.Errorf("the session's %s namespace changed", kind)
		}
	}
	return nil
}

// kill ends the init (and with it every process of the PID namespace) without waiting.
func (sandbox *sessionSandbox) kill() {
	syscall.Kill(sandbox.initPID, syscall.SIGKILL)
}

// teardown kills the init and waits until no process is left in any namespace of the set (R3). Answers an error when
// one is left after timeout.
func (sandbox *sessionSandbox) teardown(timeout time.Duration) error {
	sandbox.kill()
	deadline := time.Now().Add(timeout)
	select {
	case <-sandbox.exited:
	case <-time.After(timeout):
		return fmt.Errorf("the session init did not end within %s", timeout)
	}
	for {
		survivors, unreadable, err := sandbox.survivors()
		if err != nil {
			return fmt.Errorf("the session's namespaces cannot be checked after the teardown: %w", err)
		}
		if len(survivors) == 0 && len(unreadable) == 0 {
			return nil
		}
		if !time.Now().Before(deadline) {
			var described []string
			for _, pid := range append(append([]int{}, survivors...), unreadable...) {
				described = append(described, describeProcess(pid))
			}
			return fmt.Errorf("%d processes still in the session's namespaces and %d whose namespaces cannot be read "+
				"after %s: %s", len(survivors), len(unreadable), timeout, strings.Join(described, ", "))
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// survivors answers the processes that are in a namespace of the set (zombies have none and do not count) and the
// processes whose namespaces the core may not read (another uid's process: the core has no CAP_SYS_PTRACE; a process
// of the session that is still dying looks like this for a moment). Only a process that is gone is passed over: the
// teardown waits until both lists are empty and fails at its bound (fail closed); a /proc that cannot be listed or a
// namespace entry that cannot be read for another reason is an error at once.
func (sandbox *sessionSandbox) survivors() (survivors []int, unreadable []int, err error) {
	entries, err := readProcDirectory("/proc")
	if err != nil {
		return nil, nil, fmt.Errorf("list /proc: %w", err)
	}
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		for _, kind := range sessionNamespaceKinds {
			inode := sandbox.inodes[kind]
			if inode == 0 {
				continue
			}
			current, err := readNamespaceInode(entry.Name(), kind)
			if errors.Is(err, errProcessGone) {
				break
			}
			if errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM) {
				// a zombie holds no namespace any more (gVisor answers EACCES for its entries, Linux ENOENT)
				if processExited(entry.Name()) {
					break
				}
				unreadable = append(unreadable, pid)
				break
			}
			if err != nil {
				return nil, nil, err
			}
			if current == inode {
				survivors = append(survivors, pid)
				break
			}
		}
	}
	return survivors, unreadable, nil
}

// enterCommand prepares `<runner> <arguments…>` inside the set as uid: nsenter into every namespace of the init
// (as the namespace's root), then setpriv to the session uid with an empty bounding set and no_new_privs.
func (runner *Runner) enterCommand(sandbox *sessionSandbox, uid int, environment []string, arguments ...string) *exec.Cmd {
	prefix := "/proc/" + strconv.Itoa(sandbox.initPID) + "/ns/"
	id := strconv.Itoa(uid)
	command := exec.Command(runner.config.NsenterPath)
	command.Args = []string{"nsenter", "--user=" + prefix + "user", "--mount=" + prefix + "mnt", "--pid=" + prefix + "pid",
		"--ipc=" + prefix + "ipc", "--uts=" + prefix + "uts", "--net=" + prefix + "net", "--",
		runner.config.SetprivPath, "--reuid=" + id, "--regid=" + id, "--clear-groups", "--bounding-set=-all",
		"--inh-caps=-all", "--no-new-privs", "--", runner.executable}
	command.Args = append(command.Args, arguments...)
	command.Env = environment
	command.SysProcAttr = &syscall.SysProcAttr{}
	return command
}

// helperInside prepares a helper (`__helper <arguments…>`) inside the set as uid.
func (runner *Runner) helperInside(sandbox *sessionSandbox, uid int, environment []string, arguments ...string) *exec.Cmd {
	if !runner.config.SessionSeccomp {
		arguments = append([]string{helperNoSeccomp}, arguments...)
	}
	return runner.enterCommand(sandbox, uid, environment, append([]string{helperArgument}, arguments...)...)
}

// openDescriptor is one open descriptor of a process and what it points at.
type openDescriptor struct {
	Number string `json:"number"`
	Target string `json:"target"`
}

// listDescriptors reads /proc/<pid>/fd.
func listDescriptors(pid string) ([]openDescriptor, error) {
	entries, err := os.ReadDir("/proc/" + pid + "/fd")
	if err != nil {
		return nil, err
	}
	descriptors := make([]openDescriptor, 0, len(entries))
	for _, entry := range entries {
		target, _ := os.Readlink("/proc/" + pid + "/fd/" + entry.Name())
		descriptors = append(descriptors, openDescriptor{Number: entry.Name(), Target: target})
	}
	return descriptors, nil
}

// readInitDescriptors lists the init's descriptors. Linux gives the runner's root the entries of the (not dumpable)
// init; gVisor keeps them owned by the init's outer uid (mode 0500), which the runner without CAP_DAC_OVERRIDE may not
// read: then a helper reads them as the session's namespace root (the same outer uid), entering only the user
// namespace.
func (runner *Runner) readInitDescriptors(pid string) ([]openDescriptor, error) {
	descriptors, err := listDescriptors(pid)
	if err == nil || !errors.Is(err, os.ErrPermission) {
		return descriptors, err
	}
	command := exec.Command(runner.config.NsenterPath, "--user=/proc/"+pid+"/ns/user", "--",
		runner.executable, helperArgument, helperNoSeccomp, "descriptors", pid)
	command.Env = []string{}
	output, helperErr := command.Output()
	if helperErr != nil {
		return nil, fmt.Errorf("%v; as the namespace root: %v", err, helperErr)
	}
	descriptors = nil
	if err := json.Unmarshal(output, &descriptors); err != nil {
		return nil, fmt.Errorf("the descriptor helper answered %q: %w", output, err)
	}
	return descriptors, nil
}

// helperDescriptors is the helper side of readInitDescriptors: the list as JSON.
func helperDescriptors(pid string) error {
	descriptors, err := listDescriptors(pid)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(descriptors)
}

// probeResult is the answer of the probe helper (R6).
type probeResult struct {
	UID       int           `json:"uid"`
	Findings  []string      `json:"findings"`
	SysvIPC   sysvIPCCounts `json:"sysvIpc"`
	Processes int           `json:"processes"`
}

// probeUIDs answers the uids the probe runs as after a release: the uid the next session gets, the uid just released
// and a uid no session ever has.
func (runner *Runner) probeUIDs(released int) []int {
	runner.mutex.Lock()
	next := runner.config.UIDBase + runner.nextUID%runner.config.UIDSpan
	runner.mutex.Unlock()
	uids := []int{next}
	if released != next {
		uids = append(uids, released)
	}
	return append(uids, runner.config.ProbeUID)
}

// probe runs the writable-surface probe in a fresh namespace set as each uid (R6); any finding fails.
func (runner *Runner) probe(uids []int) error {
	for _, uid := range uids {
		if err := runner.probeAs(uid); err != nil {
			return err
		}
	}
	return nil
}

func (runner *Runner) probeAs(uid int) (err error) {
	sandbox, err := runner.startSandbox(uid)
	if err != nil {
		return fmt.Errorf("probe as uid %d: %w", uid, err)
	}
	// the probe's own set must end like a session's: a teardown error fails the probe (fail closed)
	defer func() {
		if teardownErr := sandbox.teardown(sessionTeardownTimeout); teardownErr != nil {
			err = errors.Join(err, fmt.Errorf("probe as uid %d: teardown: %w", uid, teardownErr))
		}
	}()
	arguments := []string{"probe", runner.sandboxPlan.layout.Workspace}
	command := runner.helperInside(sandbox, uid, runner.baseEnvironment(), arguments...)
	output, code, err := runHelperCommand(command, nil, nil)
	if err != nil {
		return fmt.Errorf("probe as uid %d: %w", uid, err)
	}
	var result probeResult
	if decodeErr := json.Unmarshal(output, &result); decodeErr != nil {
		return fmt.Errorf("probe as uid %d answered no result (exit %d)", uid, code)
	}
	if code != 0 || len(result.Findings) > 0 {
		return fmt.Errorf("probe as uid %d found: %s", uid, strings.Join(result.Findings, "; "))
	}
	return nil
}

// ---------------------------------------------------------------------------------------------------------------------
// The init (child side): `sandbox-runner __session-init <layout JSON>`, root of the new user namespace. fd 3 takes the
// answer ("ok" or "err <reason>") and is closed; then the init only reaps.

// RunSessionInit builds the session's file system view and reaps until it is killed.
func RunSessionInit(arguments []string) {
	result := os.NewFile(3, "result")
	var layout sandboxLayout
	err := errors.New("usage")
	if len(arguments) == 1 {
		err = json.Unmarshal([]byte(arguments[0]), &layout)
	}
	if err == nil {
		err = buildSessionRoot(layout)
	}
	if err != nil {
		result.Write([]byte("err " + err.Error()))
		result.Close()
		os.Exit(1)
	}
	// the Go runtime of the setup holds descriptors of its own (the poller): the init continues as a fresh process
	// that uses system calls only, so it holds exactly 0, 1 and 2 once it answered
	// every other descriptor (also one the runner's process inherited without close-on-exec) ends at the exec
	if entries, err := os.ReadDir("/proc/self/fd"); err == nil {
		for _, entry := range entries {
			if descriptor, err := strconv.Atoi(entry.Name()); err == nil && descriptor > 3 {
				unix.FcntlInt(uintptr(descriptor), unix.F_SETFD, unix.FD_CLOEXEC)
			}
		}
	}
	if _, err := unix.FcntlInt(3, unix.F_SETFD, 0); err != nil {
		result.Write([]byte("err keep the answer descriptor: " + err.Error()))
		os.Exit(1)
	}
	err = syscall.Exec(layout.Executable, []string{layout.Executable, sessionReaperArgument}, []string{})
	result.Write([]byte("err continue as the reaper: " + err.Error()))
	os.Exit(1)
}

// RunSessionReaper is the init after its setup: it answers "ok" on descriptor 3, closes it and reaps until it is
// killed. It opens nothing: no Go timer either (time.Sleep would start the runtime's poller, an epoll descriptor),
// only the nanosleep system call.
func RunSessionReaper() {
	// not dumpable: its /proc entries belong to the runner's root (who checks its descriptors, mounts and namespaces;
	// a dumpable init's entries would belong to its outer uid, which the runner without CAP_DAC_OVERRIDE may not
	// read), and no session process can attach to it
	if err := unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0); err != nil {
		syscall.Write(3, []byte("err not dumpable: "+err.Error()))
		os.Exit(1)
	}
	syscall.Write(3, []byte("ok"))
	syscall.Close(3)
	pause := syscall.Timespec{Nsec: 200_000_000}
	for {
		var status syscall.WaitStatus
		if _, err := syscall.Wait4(-1, &status, 0, nil); errors.Is(err, syscall.ECHILD) {
			syscall.Nanosleep(&pause, nil)
		}
	}
}

// mountFlagsOf answers the flags of a mount that a bind remount must keep (a remount inside a user namespace may not
// clear a flag the mount was locked with).
func mountFlagsOf(options []string) uintptr {
	var flags uintptr
	for _, option := range options {
		switch option {
		case "nosuid":
			flags |= unix.MS_NOSUID
		case "nodev":
			flags |= unix.MS_NODEV
		case "noexec":
			flags |= unix.MS_NOEXEC
		case "noatime":
			flags |= unix.MS_NOATIME
		case "nodiratime":
			flags |= unix.MS_NODIRATIME
		case "relatime":
			flags |= unix.MS_RELATIME
		}
	}
	return flags
}

// remountBelow remounts every mount at or below target with extra flags added (read-only, nosuid, nodev), keeping
// the flags each one has.
func remountBelow(target string, extra uintptr) error {
	data, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return err
	}
	for _, entry := range parseMountInfoEntries(data) {
		if entry.point != target && !strings.HasPrefix(entry.point, target+"/") {
			continue
		}
		flags := unix.MS_BIND | unix.MS_REMOUNT | extra | mountFlagsOf(entry.options)
		if err := unix.Mount("", entry.point, "", flags, ""); err != nil {
			return fmt.Errorf("remount %s: %w", strings.TrimPrefix(entry.point, target), err)
		}
	}
	return nil
}

func buildSessionRoot(layout sandboxLayout) error {
	root := layout.Root
	step := func(name string, err error) error {
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		return nil
	}
	if err := step("private mounts", unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, "")); err != nil {
		return err
	}
	if err := step("root", unix.Mount("tmpfs", root, "tmpfs", unix.MS_NOSUID|unix.MS_NODEV, "size=1m,nr_inodes=4096,mode=0755")); err != nil {
		return err
	}
	at := func(path string) string { return filepath.Join(root, path) }
	for _, name := range layout.ImageDirs {
		target := at(name)
		if err := os.Mkdir(target, 0o755); err != nil {
			return step("mkdir /"+name, err)
		}
		if err := unix.Mount("/"+name, target, "", unix.MS_BIND|unix.MS_REC, ""); err != nil {
			return step("bind /"+name, err)
		}
		if err := remountBelow(target, unix.MS_RDONLY|unix.MS_NOSUID|unix.MS_NODEV); err != nil {
			return step("read-only /"+name, err)
		}
	}
	for name, target := range layout.ImageLinks {
		if err := os.Symlink(target, at(name)); err != nil {
			return step("link /"+name, err)
		}
	}
	// the session tmpfs at /run: /tmp, /var/tmp and /dev/shm are its directories
	run := at(sessionRunDir)
	if err := os.Mkdir(run, 0o755); err != nil {
		return step("mkdir /run", err)
	}
	options := fmt.Sprintf("size=%d,nr_inodes=%d,mode=0755", layout.TmpfsBytes, layout.TmpfsInodes)
	if err := step("session tmpfs", unix.Mount("tmpfs", run, "tmpfs", unix.MS_NOSUID|unix.MS_NODEV, options)); err != nil {
		return err
	}
	for _, part := range []string{sessionTmpPart, sessionVarTmpPart, sessionShmPart, sessionLockPart} {
		if err := os.Mkdir(filepath.Join(run, part), 0o777); err != nil {
			return step("mkdir /run/"+part, err)
		}
		if err := os.Chmod(filepath.Join(run, part), 0o1777); err != nil {
			return step("chmod /run/"+part, err)
		}
	}
	bind := func(source, target string) error {
		return unix.Mount(source, target, "", unix.MS_BIND, "")
	}
	if err := os.Mkdir(at("tmp"), 0o755); err != nil {
		return step("mkdir /tmp", err)
	}
	if err := step("bind /tmp", bind(filepath.Join(run, sessionTmpPart), at("tmp"))); err != nil {
		return err
	}
	if layout.VarTmp {
		if err := step("bind /var/tmp", bind(filepath.Join(run, sessionVarTmpPart), at("var/tmp"))); err != nil {
			return err
		}
	}
	// the workspace (read-write, nosuid, nodev)
	workspace := at(layout.Workspace)
	if err := os.Mkdir(workspace, 0o755); err != nil {
		return step("mkdir the workspace", err)
	}
	if err := step("bind the workspace", bind(layout.Workspace, workspace)); err != nil {
		return err
	}
	if err := step("workspace flags", remountBelow(workspace, unix.MS_NOSUID|unix.MS_NODEV)); err != nil {
		return err
	}
	// a new /proc for the new PID namespace
	if err := os.Mkdir(at("proc"), 0o555); err != nil {
		return step("mkdir /proc", err)
	}
	if err := step("proc", unix.Mount("proc", at("proc"), "proc", unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOEXEC, "")); err != nil {
		return err
	}
	// a minimal /dev
	dev := at("dev")
	if err := os.Mkdir(dev, 0o755); err != nil {
		return step("mkdir /dev", err)
	}
	if err := step("dev", unix.Mount("tmpfs", dev, "tmpfs", unix.MS_NOSUID|unix.MS_NOEXEC, "size=64k,nr_inodes=64,mode=0755")); err != nil {
		return err
	}
	devices := slices.Clone(sessionDevices)
	if layout.Fuse {
		devices = append(devices, "fuse")
	}
	for _, device := range devices {
		target := filepath.Join(dev, device)
		file, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return step("node /dev/"+device, err)
		}
		file.Close()
		if err := step("bind /dev/"+device, bind("/dev/"+device, target)); err != nil {
			return err
		}
	}
	for _, directory := range []string{"pts", "mqueue", "shm"} {
		if err := os.Mkdir(filepath.Join(dev, directory), 0o755); err != nil {
			return step("mkdir /dev/"+directory, err)
		}
	}
	if err := step("devpts", unix.Mount("devpts", filepath.Join(dev, "pts"), "devpts", unix.MS_NOSUID|unix.MS_NOEXEC,
		"newinstance,ptmxmode=0666,mode=0620")); err != nil {
		return err
	}
	if err := step("mqueue", unix.Mount("mqueue", filepath.Join(dev, "mqueue"), "mqueue",
		unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOEXEC, "")); err != nil {
		return err
	}
	if err := step("bind /dev/shm", bind(filepath.Join(run, sessionShmPart), filepath.Join(dev, "shm"))); err != nil {
		return err
	}
	links := map[string]string{"ptmx": "pts/ptmx", "fd": "/proc/self/fd", "stdin": "/proc/self/fd/0",
		"stdout": "/proc/self/fd/1", "stderr": "/proc/self/fd/2"}
	for name, target := range links {
		if err := os.Symlink(target, filepath.Join(dev, name)); err != nil {
			return step("link /dev/"+name, err)
		}
	}
	if err := step("dev read-only", unix.Mount("", dev, "", unix.MS_REMOUNT|unix.MS_RDONLY|unix.MS_NOSUID|unix.MS_NOEXEC,
		"size=64k,nr_inodes=64,mode=0755")); err != nil {
		return err
	}
	// the runner's socket directory (the drive CLI's socket)
	if layout.SocketDir != "" {
		target := at(sessionSocketDir)
		if err := os.Mkdir(target, 0o755); err != nil {
			return step("mkdir /run/runner", err)
		}
		if err := step("bind /run/runner", bind(layout.SocketDir, target)); err != nil {
			return err
		}
		if err := step("socket directory flags", remountBelow(target, unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOEXEC)); err != nil {
			return err
		}
	}
	// into the new root; the old one goes
	old := filepath.Join(root, ".old")
	if err := os.Mkdir(old, 0o700); err != nil {
		return step("mkdir the old root", err)
	}
	if err := step("pivot_root", unix.PivotRoot(root, old)); err != nil {
		return err
	}
	if err := step("chdir", unix.Chdir("/")); err != nil {
		return err
	}
	if err := step("detach the old root", unix.Unmount("/.old", unix.MNT_DETACH)); err != nil {
		return err
	}
	if err := step("remove the old root", os.Remove("/.old")); err != nil {
		return err
	}
	if err := step("root read-only", unix.Mount("", "/", "", unix.MS_REMOUNT|unix.MS_BIND|unix.MS_RDONLY|unix.MS_NOSUID|unix.MS_NODEV, "")); err != nil {
		return err
	}
	if err := step("loopback", loopbackUp()); err != nil {
		return err
	}
	return step("hostname", unix.Sethostname([]byte("sandbox")))
}

// loopbackUp brings lo up in the new network namespace.
func loopbackUp() error {
	socket, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(socket)
	request, err := unix.NewIfreq("lo")
	if err != nil {
		return err
	}
	request.SetUint16(unix.IFF_UP | unix.IFF_LOOPBACK | unix.IFF_RUNNING)
	return unix.IoctlIfreq(socket, unix.SIOCSIFFLAGS, request)
}

// ---------------------------------------------------------------------------------------------------------------------
// The probe (helper side, as a uid inside a fresh namespace set; R6)

// helperProbe checks that a fresh session would find nothing: the session tmpfs holds only its empty parts, the
// workspace is empty, no SysV IPC object and no POSIX queue exists, no other process is visible, and every mount the
// probe can write to is one of its own fresh mounts. It prints a probeResult and exits 1 on a finding.
func helperProbe(workspace string) error {
	result := probeResult{UID: os.Getuid(), Findings: []string{}}
	finding := func(format string, values ...any) {
		result.Findings = append(result.Findings, fmt.Sprintf(format, values...))
	}
	expectEmpty := func(directory string) {
		entries, err := os.ReadDir(directory)
		if err != nil {
			finding("%s cannot be read: %v", directory, err)
			return
		}
		for _, entry := range entries {
			if directory == workspace && entry.Name() == lostAndFound {
				continue
			}
			finding("%s holds %s", directory, entry.Name())
		}
	}
	for _, directory := range []string{"/tmp", "/var/tmp", "/dev/shm", "/dev/mqueue", sessionRunDir + "/" + sessionLockPart, workspace} {
		if _, err := os.Stat(directory); errors.Is(err, os.ErrNotExist) && directory == "/var/tmp" {
			continue
		}
		expectEmpty(directory)
	}
	runEntries, err := os.ReadDir(sessionRunDir)
	if err != nil {
		finding("%s cannot be read: %v", sessionRunDir, err)
	}
	for _, entry := range runEntries {
		if !slices.Contains([]string{sessionTmpPart, sessionVarTmpPart, sessionShmPart, sessionLockPart, filepath.Base(sessionSocketDir)}, entry.Name()) {
			finding("%s holds %s", sessionRunDir, entry.Name())
		}
	}
	counts, err := countSysvIPCObjects()
	if err != nil {
		finding("SysV IPC objects cannot be counted: %v", err)
	}
	result.SysvIPC = counts
	if counts.total() > 0 {
		finding("%d SysV IPC objects exist", counts.total())
	}
	if objects, err := readSysvIPCObjects(sysvIPCDirectory); err == nil && len(objects) > 0 {
		finding("%d SysV IPC objects listed", len(objects))
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		finding("SysV IPC listing cannot be read: %v", err)
	}
	processes, err := os.ReadDir("/proc")
	if err != nil {
		finding("/proc cannot be read: %v", err)
	}
	self := os.Getpid()
	for _, entry := range processes {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		result.Processes++
		if pid != 1 && pid != self {
			finding("process %d is visible", pid)
		}
	}
	// every writable mount must be one of the fresh ones; the read-only ones cannot be written at all
	mountInfo, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		finding("mounts cannot be read: %v", err)
	}
	fresh := map[string]bool{sessionRunDir: true, "/tmp": true, "/var/tmp": true, "/dev/shm": true, "/dev/pts": true,
		"/dev/mqueue": true, "/proc": true, workspace: true, sessionSocketDir: true}
	for _, entry := range parseMountInfoEntries(mountInfo) {
		if entry.readOnly() || fresh[entry.point] {
			continue
		}
		if strings.HasPrefix(entry.point, "/dev/") {
			// the bound device nodes are writable by design (null, zero, full, random, urandom, tty, fuse)
			if slices.Contains(append(slices.Clone(sessionDevices), "fuse"), strings.TrimPrefix(entry.point, "/dev/")) {
				continue
			}
		}
		finding("writable mount %s (%s)", entry.point, entry.fsType)
	}
	encoded, _ := json.Marshal(result)
	os.Stdout.Write(encoded)
	if len(result.Findings) > 0 {
		os.Exit(helperExitFailed)
	}
	return nil
}

// startUp prepares the runner at its start. The wipe comes first: a container restart keeps the workspace volume and
// the emptyDirs, and the start check's probe requires them empty, so a restart after a crash or a broken release would
// otherwise stop at the probe on every start (a crash loop that never wipes). A failed wipe leaves the runner broken
// (it takes no session; /healthz answers 503) and skips the start check, which could only report the residue. Answers
// the wipe's error and the error that stops the start (start check, measurement).
func (runner *Runner) startUp() (wipeErr error, err error) {
	if wipeErr = runner.Wipe(); wipeErr != nil {
		runner.mutex.Lock()
		runner.state = StateBroken
		runner.mutex.Unlock()
	} else if err = runner.setUpSessionNamespaces(); err != nil {
		return nil, err
	}
	return wipeErr, runner.measure()
}

// setUpSessionNamespaces plans the session namespaces and proves them once (start check): a namespace set is built
// and checked against the allowlist, and the probe runs in it as the probe uid. Off for an unprivileged runner (no
// uid switch to protect) and when RUNNER_SESSION_NAMESPACES=0.
func (runner *Runner) setUpSessionNamespaces() error {
	if !runner.privileged || !runner.config.SessionNamespaces {
		runner.logger.Warn("sessions run without namespaces of their own", "privileged", runner.privileged,
			"sessionNamespaces", runner.config.SessionNamespaces)
		return nil
	}
	for _, directory := range []string{runner.config.SessionRoot, runner.config.SessionSocketDir} {
		if err := os.MkdirAll(directory, 0o755); err != nil {
			return fmt.Errorf("create %s: %w", directory, err)
		}
		if err := os.Chmod(directory, 0o755); err != nil {
			return fmt.Errorf("chmod %s: %w", directory, err)
		}
	}
	for _, tool := range []string{runner.config.NsenterPath, runner.config.SetprivPath} {
		if _, err := os.Stat(tool); err != nil {
			return fmt.Errorf("%s: %w", tool, err)
		}
	}
	mountInfo, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return err
	}
	plan, err := planSandbox(runner.config, "/", mountInfo)
	if err != nil {
		return err
	}
	runner.sandboxPlan = plan
	started := time.Now()
	if err := runner.probe([]int{runner.config.ProbeUID}); err != nil {
		runner.sandboxPlan = nil
		return fmt.Errorf("start check: %w", err)
	}
	runner.logger.Info("session namespaces ready", "allowlistSha256", plan.digest, "imageDirs", len(plan.layout.ImageDirs),
		"tmpfsBytes", plan.layout.TmpfsBytes, "startCheckMs", time.Since(started).Milliseconds())
	return nil
}

// outerPID translates a pid of the session's PID namespace into the runner's (0: not found).
func (sandbox *sessionSandbox) outerPID(inner int) int {
	entries, _ := os.ReadDir("/proc")
	want := strconv.Itoa(inner)
	for _, entry := range entries {
		if _, err := strconv.Atoi(entry.Name()); err != nil {
			continue
		}
		if namespaceInode(entry.Name(), "pid") != sandbox.inodes["pid"] {
			continue
		}
		status, err := os.ReadFile("/proc/" + entry.Name() + "/status")
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(status), "\n") {
			if fields := strings.Fields(line); len(fields) > 1 && fields[0] == "NSpid:" && fields[len(fields)-1] == want {
				pid, _ := strconv.Atoi(entry.Name())
				return pid
			}
		}
	}
	return 0
}

// runnerMeasurement is what the runner states about its own build and isolation in the signed status: the SHA-256 of
// its binary, whether sessions get their own namespaces and the digest of the mount allowlist they are checked
// against. Reported only in 2.0.0; comparing it with expected values (an integrity trigger) is for a later release.
type runnerMeasurement struct {
	BinarySHA256      string `json:"binarySha256"`
	SessionNamespaces bool   `json:"sessionNamespaces"`
	AllowlistDigest   string `json:"allowlistDigest,omitempty"`
}

// measure computes the measurement once at start (the binary is read in full; an unreadable binary is an error).
func (runner *Runner) measure() error {
	file, err := os.Open(runner.executable)
	if err != nil {
		return fmt.Errorf("measure the runner binary: %w", err)
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return fmt.Errorf("measure the runner binary: %w", err)
	}
	measurement := runnerMeasurement{BinarySHA256: hex.EncodeToString(hash.Sum(nil))}
	if runner.sandboxPlan != nil {
		measurement.SessionNamespaces = true
		measurement.AllowlistDigest = runner.sandboxPlan.digest
	}
	runner.measurement = measurement
	return nil
}
