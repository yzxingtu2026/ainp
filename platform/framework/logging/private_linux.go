package logging

import (
	"errors"
	"os"
	"syscall"
)

// Deployment precreates this file in a root-controlled directory. A worker
// may append through group write permission, but only root may read it.
func openPrivateLog(path string) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Uid != 0 ||
		(info.Mode().Perm() != 0600 && info.Mode().Perm() != 0620) {
		file.Close()
		return nil, errors.New("invalid private diagnostic file")
	}
	return file, nil
}
