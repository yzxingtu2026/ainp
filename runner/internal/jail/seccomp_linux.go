//go:build linux && (amd64 || arm64)

package jail

import (
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	seccompRetAllow       = 0x7fff0000
	seccompRetErrno       = 0x00050000
	seccompRetKillProcess = 0x80000000
	auditArchX8664        = 0xc000003e
	auditArchAarch64      = 0xc00000b7
)

type sockFilter struct {
	code uint16
	jt   uint8
	jf   uint8
	k    uint32
}

type sockFprog struct {
	len    uint16
	_      [6]byte
	filter *sockFilter
}

// deniedSyscalls blocks namespace/mount manipulation, host introspection and
// kernel attack surface. Everything else is allowed so toolchains keep working;
// the mount/pid/user namespaces already confine what allowed calls can reach.
var deniedSyscalls = []uint32{
	unix.SYS_MOUNT, unix.SYS_UMOUNT2, unix.SYS_PIVOT_ROOT, unix.SYS_CHROOT,
	unix.SYS_UNSHARE, unix.SYS_SETNS,
	unix.SYS_FSOPEN, unix.SYS_FSMOUNT, unix.SYS_FSPICK, unix.SYS_MOVE_MOUNT,
	unix.SYS_OPEN_TREE, unix.SYS_MOUNT_SETATTR,
	unix.SYS_PTRACE, unix.SYS_PROCESS_VM_READV, unix.SYS_PROCESS_VM_WRITEV,
	unix.SYS_PIDFD_GETFD, unix.SYS_PROCESS_MADVISE,
	unix.SYS_OPEN_BY_HANDLE_AT, unix.SYS_NAME_TO_HANDLE_AT,
	unix.SYS_BPF, unix.SYS_PERF_EVENT_OPEN, unix.SYS_USERFAULTFD,
	unix.SYS_IO_URING_SETUP, unix.SYS_IO_URING_ENTER, unix.SYS_IO_URING_REGISTER,
	unix.SYS_KEXEC_LOAD, unix.SYS_KEXEC_FILE_LOAD,
	unix.SYS_INIT_MODULE, unix.SYS_FINIT_MODULE, unix.SYS_DELETE_MODULE,
	unix.SYS_REBOOT, unix.SYS_SWAPON, unix.SYS_SWAPOFF,
	unix.SYS_MKNODAT,
	unix.SYS_FANOTIFY_INIT, unix.SYS_ADD_KEY, unix.SYS_REQUEST_KEY, unix.SYS_KEYCTL,
	unix.SYS_SETTIMEOFDAY, unix.SYS_CLOCK_SETTIME, unix.SYS_ADJTIMEX,
	unix.SYS_SETHOSTNAME, unix.SYS_SETDOMAINNAME, unix.SYS_SYSLOG,
	unix.SYS_PERSONALITY, unix.SYS_LOOKUP_DCOOKIE, unix.SYS_REMAP_FILE_PAGES,
	unix.SYS_ACCT, unix.SYS_QUOTACTL,
}

func applySeccomp() error {
	arch := uint32(auditArchAarch64)
	if runtime.GOARCH == "amd64" {
		arch = auditArchX8664
	}
	filter := []sockFilter{
		{code: 0x20, k: 4}, // LD|W|ABS: architecture
		{code: 0x15, jt: 1, jf: 0, k: arch},
		{code: 0x06, k: seccompRetKillProcess},
		{code: 0x20, k: 0}, // LD|W|ABS: syscall number
	}
	for _, nr := range append(deniedSyscalls, archDeniedSyscalls...) {
		filter = append(filter,
			sockFilter{code: 0x15, jt: 0, jf: 1, k: nr},
			sockFilter{code: 0x06, k: seccompRetErrno | uint32(syscall.EPERM)},
		)
	}
	filter = append(filter, sockFilter{code: 0x06, k: seccompRetAllow})
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return err
	}
	prog := sockFprog{len: uint16(len(filter)), filter: &filter[0]}
	_, _, errno := syscall.Syscall6(unix.SYS_PRCTL, unix.PR_SET_SECCOMP, unix.SECCOMP_MODE_FILTER, uintptr(unsafe.Pointer(&prog)), 0, 0, 0)
	if errno != 0 {
		return errno
	}
	return nil
}
