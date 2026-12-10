//go:build !linux || (!amd64 && !arm64)

package jail

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/yzxingtu2026/ainp/runner/internal/exec"
)

var unsupported = errors.New("jail 后端仅支持 Linux（amd64/arm64）节点；其他环境请显式使用 -backend stub")

func CheckRootfs(string) error { return unsupported }

func Probe() error { return unsupported }

func (Executor) Run(context.Context, exec.Request, io.Writer, io.Writer) (int, error) {
	return 1, unsupported
}

func ChildMain() {
	fmt.Fprintln(os.Stderr, unsupported)
	os.Exit(125)
}
