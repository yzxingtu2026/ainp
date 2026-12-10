//go:build linux && amd64

package jail

import "golang.org/x/sys/unix"

// Legacy x86-only syscalls absent from the arm64 generic table.
var archDeniedSyscalls = []uint32{
	unix.SYS_CREATE_MODULE, unix.SYS_GET_KERNEL_SYMS, unix.SYS_QUERY_MODULE,
	unix.SYS_NFSSERVCTL, unix.SYS_USELIB, unix.SYS_IOPL, unix.SYS_IOPERM,
	unix.SYS_MKNOD,
}
