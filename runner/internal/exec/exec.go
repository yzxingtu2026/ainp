// Package exec defines the node-local interface. This release has a fixed-output stub.
package exec

import (
	"context"
	"io"
	"time"
)

type Limits struct {
	CPUSeconds  int
	MemoryBytes int64
	PIDs        int
	DiskBytes   int64
}

type Request struct {
	Command string
	Env     map[string]string
	Workdir string
	Timeout time.Duration
	Limits  Limits
}

type Executor interface {
	Run(context.Context, Request, io.Writer, io.Writer) (int, error)
}

const Marker = "[AINP sandbox stub] no command executed\n"

type Stub struct{}

func (Stub) Run(ctx context.Context, _ Request, stdout, _ io.Writer) (int, error) {
	if err := ctx.Err(); err != nil {
		return 1, err
	}
	if _, err := io.WriteString(stdout, Marker); err != nil {
		return 1, err
	}
	return 0, nil
}
