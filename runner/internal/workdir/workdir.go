// Package workdir manages private, persistent directories for trusted claim owners.
package workdir

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	protocol "github.com/yzxingtu2026/ainp/platform/framework/sandboxrunner"
)

type Store struct {
	Root      string
	Quota     int64
	Retention time.Duration
}

var denied = errors.New("工作目录路径、属主或权限不符合要求")

func identity(s string) bool {
	return s != "" && s != "." && s != ".." && len(s) <= 128 && protocol.ValidWorkdir(s) && !strings.Contains(s, "/")
}

func private(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && info.IsDir() && info.Mode().Perm() == 0700 && int(stat.Uid) == os.Geteuid()
}

// Descend one component at a time. O_NOFOLLOW also rejects links into a sibling user's tree.
func descend(parent *os.File, name string) (*os.File, error) {
	fd := int(parent.Fd())
	if err := syscall.Mkdirat(fd, name, 0700); err != nil && err != syscall.EEXIST {
		return nil, denied
	}
	childFD, err := syscall.Openat(fd, name, syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, denied
	}
	f := os.NewFile(uintptr(childFD), name)
	info, err := f.Stat()
	if err != nil || !private(info) {
		f.Close()
		return nil, denied
	}
	return f, nil
}

func (s Store) Prepare(tenant, user, relative string) (string, error) {
	if !identity(tenant) || !identity(user) || !protocol.ValidWorkdir(relative) || !filepath.IsAbs(s.Root) {
		return "", denied
	}
	if err := os.MkdirAll(s.Root, 0700); err != nil {
		return "", denied
	}
	fd, err := syscall.Open(s.Root, syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return "", denied
	}
	root := os.NewFile(uintptr(fd), s.Root)
	defer root.Close()
	info, err := root.Stat()
	if err != nil || !private(info) {
		return "", denied
	}
	t, err := descend(root, tenant)
	if err != nil {
		return "", err
	}
	defer t.Close()
	u, err := descend(t, user)
	if err != nil {
		return "", err
	}
	defer u.Close()
	skills, err := descend(u, "skills")
	if err != nil {
		return "", err
	}
	skills.Close()
	owner := filepath.Join(s.Root, tenant, user)
	if s.Quota > 0 {
		var used int64
		err = filepath.WalkDir(owner, func(_ string, entry fs.DirEntry, err error) error {
			if err != nil {
				return denied
			}
			info, err := entry.Info()
			if err != nil {
				return denied
			}
			used += info.Size()
			if used > s.Quota {
				return errors.New("用户工作目录已超出磁盘配额")
			}
			return nil
		})
		if err != nil {
			return "", err
		}
	}
	current := u
	defer func() {
		if current != u {
			current.Close()
		}
	}()
	for _, component := range strings.Split(filepath.Clean(relative), string(os.PathSeparator)) {
		if component == "." {
			continue
		}
		next, err := descend(current, component)
		if err != nil {
			return "", err
		}
		if current != u {
			current.Close()
		}
		current = next
	}
	now := syscall.NsecToTimeval(time.Now().UnixNano())
	if err := syscall.Futimes(int(u.Fd()), []syscall.Timeval{now, now}); err != nil {
		return "", denied
	}
	return filepath.Join(owner, relative), nil
}

// Prune runs at startup with the node data lock held. Retention zero preserves every directory.
func (s Store) Prune(now time.Time) error {
	if s.Retention == 0 {
		return nil
	}
	info, err := os.Lstat(s.Root)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil || !private(info) {
		return denied
	}
	tenants, err := os.ReadDir(s.Root)
	if err != nil {
		return denied
	}
	for _, t := range tenants {
		info, err := t.Info()
		if err != nil || !identity(t.Name()) || !private(info) {
			return denied
		}
		dir := filepath.Join(s.Root, t.Name())
		users, err := os.ReadDir(dir)
		if err != nil {
			return denied
		}
		for _, u := range users {
			info, err := u.Info()
			if err != nil || !identity(u.Name()) || !private(info) {
				return denied
			}
			if now.Sub(info.ModTime()) > s.Retention {
				if err := os.RemoveAll(filepath.Join(dir, u.Name())); err != nil {
					return denied
				}
			}
		}
	}
	return nil
}
