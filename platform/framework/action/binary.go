package action

import (
	"context"
	"io"
)

// BinaryResult is written by the HTTP adapter after the Action permission gate.
// Write must consume bounded data and stop when ctx is cancelled.
type BinaryResult struct {
	ContentType string
	Filename    string
	Write       func(context.Context, io.Writer) error
}
