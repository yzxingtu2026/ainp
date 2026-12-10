// Package jail runs job commands in per-job Linux namespaces with seccomp and rlimits.
package jail

// ChildArg marks the internal re-exec entry point; it is not a public CLI command.
const ChildArg = "__jail_child"

type Executor struct {
	Rootfs     string
	StateDir   string
	CgroupRoot string
}
