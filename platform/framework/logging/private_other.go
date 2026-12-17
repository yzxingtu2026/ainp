//go:build !linux

package logging

import (
	"errors"
	"os"
)

func openPrivateLog(string) (*os.File, error) {
	return nil, errors.New("private diagnostic file requires Linux ownership checks")
}
