package main

// Counting the SysV IPC objects of the caller's IPC namespace without /proc/sysvipc. gVisor does not list them there
// (measured in S0); the control calls SHM_INFO, MSG_INFO and SEM_INFO answer how many objects of each kind exist, and
// gVisor implements them. A failing call is an error: a count that cannot be read never counts as zero.

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Commands of the control calls (linux/ipc.h, linux/shm.h, linux/msg.h, linux/sem.h).
const (
	ipcShmInfo = 14
	ipcMsgInfo = 12
	ipcSemInfo = 19
)

// sysvIPCCounts is the number of objects of each kind in an IPC namespace.
type sysvIPCCounts struct {
	SharedMemory  int `json:"shm"`
	MessageQueues int `json:"msg"`
	Semaphores    int `json:"sem"`
}

func (counts sysvIPCCounts) total() int {
	return counts.SharedMemory + counts.MessageQueues + counts.Semaphores
}

// countSysvIPCObjects reads the counts of the caller's IPC namespace (a variable for the tests).
var countSysvIPCObjects = func() (sysvIPCCounts, error) {
	var counts sysvIPCCounts
	// struct shm_info: the first int is used_ids
	var shmInfo [128]byte
	if _, _, errno := unix.Syscall(unix.SYS_SHMCTL, 0, ipcShmInfo, uintptr(unsafe.Pointer(&shmInfo[0]))); errno != 0 {
		return counts, fmt.Errorf("shmctl SHM_INFO: %w", errno)
	}
	counts.SharedMemory = int(*(*int32)(unsafe.Pointer(&shmInfo[0])))
	// struct msginfo: with MSG_INFO, msgpool (the first int) is the number of queues in use
	var msgInfo [64]byte
	if _, _, errno := unix.Syscall(unix.SYS_MSGCTL, 0, ipcMsgInfo, uintptr(unsafe.Pointer(&msgInfo[0]))); errno != 0 {
		return counts, fmt.Errorf("msgctl MSG_INFO: %w", errno)
	}
	counts.MessageQueues = int(*(*int32)(unsafe.Pointer(&msgInfo[0])))
	// struct seminfo: with SEM_INFO, semusz (the eighth int) is the number of semaphore sets in use
	var semInfo [64]byte
	if _, _, errno := unix.Syscall6(unix.SYS_SEMCTL, 0, 0, ipcSemInfo, uintptr(unsafe.Pointer(&semInfo[0])), 0, 0); errno != 0 {
		return counts, fmt.Errorf("semctl SEM_INFO: %w", errno)
	}
	counts.Semaphores = int(*(*int32)(unsafe.Pointer(&semInfo[28])))
	if counts.SharedMemory < 0 || counts.MessageQueues < 0 || counts.Semaphores < 0 {
		return counts, fmt.Errorf("SysV IPC counts out of range: %+v", counts)
	}
	return counts, nil
}
