package main

// SysV IPC objects of a session (README "Session isolation"). Shared memory segments, semaphore sets and message
// queues outlive the processes that made them, and the pod's IPC namespace is shared by every session the runner
// holds one after the other: the wipe removes every object a session uid created or owns. The runner itself holds no
// CAP_IPC_OWNER (only SETUID, SETGID and KILL), so the removal runs as that uid (`ipcwipe` helper): the creator and
// the owner of an object may always remove it. The listing comes from /proc/sysvipc. Where it is missing (gVisor) the
// runner counts the objects with the IPC control calls (sysv_count.go): none is fine, any is a failure, because it
// cannot tell whose they are (fail closed). With session namespaces (sandbox.go) every session has its own IPC
// namespace, which ends with the session; this wipe then checks the runner's own namespace only. POSIX message queues
// are files of /dev/mqueue, a wipe directory.

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// sysvIPCDirectory is where the kernel lists the SysV IPC objects (a variable for the tests).
var sysvIPCDirectory = "/proc/sysvipc"

// sysvIPCTables: the listing file of each kind and the column of its id.
var sysvIPCTables = []struct {
	kind     string
	idColumn string
}{
	{"shm", "shmid"},
	{"sem", "semid"},
	{"msg", "msqid"},
}

// sysvIPCObject is one listed object.
type sysvIPCObject struct {
	kind string
	id   int
	uid  int
	cuid int
}

// readSysvIPCObjects lists every SysV IPC object; os.ErrNotExist when the directory is not there.
func readSysvIPCObjects(directory string) ([]sysvIPCObject, error) {
	if _, err := os.Stat(directory); err != nil {
		return nil, err
	}
	var objects []sysvIPCObject
	for _, table := range sysvIPCTables {
		file, err := os.Open(filepath.Join(directory, table.kind))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		scanner := bufio.NewScanner(file)
		columns := map[string]int{}
		for scanner.Scan() {
			fields := strings.Fields(scanner.Text())
			if len(columns) == 0 {
				for index, name := range fields {
					columns[name] = index
				}
				for _, required := range []string{table.idColumn, "uid", "cuid"} {
					if _, ok := columns[required]; !ok {
						file.Close()
						return nil, fmt.Errorf("sysvipc %s: no column %s", table.kind, required)
					}
				}
				continue
			}
			if len(fields) < len(columns) {
				continue
			}
			object := sysvIPCObject{kind: table.kind}
			var parseErrs [3]error
			object.id, parseErrs[0] = strconv.Atoi(fields[columns[table.idColumn]])
			object.uid, parseErrs[1] = strconv.Atoi(fields[columns["uid"]])
			object.cuid, parseErrs[2] = strconv.Atoi(fields[columns["cuid"]])
			if err := errors.Join(parseErrs[:]...); err != nil {
				file.Close()
				return nil, fmt.Errorf("sysvipc %s: %w", table.kind, err)
			}
			objects = append(objects, object)
		}
		scanErr := scanner.Err()
		file.Close()
		if scanErr != nil {
			return nil, scanErr
		}
	}
	return objects, nil
}

// sessionSysvIPCObjects answers the objects a session uid created or owns (none in unprivileged mode: there is no uid
// separation to protect, and the objects of the developer's own uid are none of the runner's business; none when the
// kernel does not list them).
func (runner *Runner) sessionSysvIPCObjects() ([]sysvIPCObject, error) {
	if !runner.privileged {
		return nil, nil
	}
	objects, err := readSysvIPCObjects(sysvIPCDirectory)
	if errors.Is(err, os.ErrNotExist) {
		// not listed (gVisor): count them; an object nobody can attribute fails the wipe
		if runner.ipcUnlistedLogged.CompareAndSwap(false, true) {
			runner.logger.Info("SysV IPC objects are not listed (no " + sysvIPCDirectory + "); the wipe counts them instead")
		}
		counts, countErr := countSysvIPCObjects()
		if countErr != nil {
			return nil, fmt.Errorf("count SysV IPC objects: %w", countErr)
		}
		if counts.total() > 0 {
			return nil, fmt.Errorf("%d SysV IPC objects exist and %s does not list them (shm %d, msg %d, sem %d)",
				counts.total(), sysvIPCDirectory, counts.SharedMemory, counts.MessageQueues, counts.Semaphores)
		}
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list SysV IPC objects: %w", err)
	}
	var owned []sysvIPCObject
	for _, object := range objects {
		if runner.sessionOwned(object.cuid) || runner.sessionOwned(object.uid) {
			owned = append(owned, object)
		}
	}
	return owned, nil
}

// wipeSysvIPC removes the SysV IPC objects of session uids, each as its creator (or its owner when the creator is the
// runner's uid).
func (runner *Runner) wipeSysvIPC() error {
	objects, err := runner.sessionSysvIPCObjects()
	if err != nil {
		return err
	}
	uids := map[int]bool{}
	for _, object := range objects {
		if runner.sessionOwned(object.cuid) {
			uids[object.cuid] = true
		}
		if runner.sessionOwned(object.uid) {
			uids[object.uid] = true
		}
	}
	ordered := make([]int, 0, len(uids))
	for uid := range uids {
		ordered = append(ordered, uid)
	}
	sort.Ints(ordered)
	for _, uid := range ordered {
		if err := runner.killAll(uid); err != nil {
			return fmt.Errorf("kill the processes of uid %d: %w", uid, err)
		}
		if _, code, err := runner.runHelper(uid, runner.baseEnvironment(), nil, "ipcwipe", sysvIPCDirectory); err != nil || code != 0 {
			return fmt.Errorf("ipcwipe helper failed for uid %d (exit %d)", uid, code)
		}
	}
	return nil
}

// helperIPCWipe (as the session uid): removes every listed SysV IPC object the uid created or owns. An object that is
// gone already counts as removed.
func helperIPCWipe(directory string) error {
	objects, err := readSysvIPCObjects(directory)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	uid := os.Getuid()
	var errs []error
	for _, object := range objects {
		if object.cuid != uid && object.uid != uid {
			continue
		}
		var removeErr error
		switch object.kind {
		case "shm":
			_, removeErr = unix.SysvShmCtl(object.id, unix.IPC_RMID, nil)
		case "sem":
			_, _, errno := unix.Syscall6(unix.SYS_SEMCTL, uintptr(object.id), 0, unix.IPC_RMID, 0, 0, 0)
			if errno != 0 {
				removeErr = errno
			}
		case "msg":
			_, _, errno := unix.Syscall(unix.SYS_MSGCTL, uintptr(object.id), unix.IPC_RMID, 0)
			if errno != 0 {
				removeErr = errno
			}
		}
		if removeErr != nil && !errors.Is(removeErr, unix.EINVAL) && !errors.Is(removeErr, unix.EIDRM) {
			errs = append(errs, fmt.Errorf("%s %d: %w", object.kind, object.id, removeErr))
		}
	}
	return errors.Join(errs...)
}
