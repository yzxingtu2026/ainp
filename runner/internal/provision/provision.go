// Package provision installs immutable toolchain archives into an owner-private root.
package provision

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/yzxingtu2026/ainp/runner/internal/transport"
)

const maxDownload = 1 << 30
const maxExtracted = 4 << 30
const marker = ".ainp-sha256"

var invalid = errors.New("rootfs 包格式或工具清单无效，请核对版本与 SHA256 后重新启动")
var required = []string{"python3", "pip", "node", "npm", "pnpm", "git", "curl"}

func validTree(dir, digest string) bool {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return false
	}
	data, err := os.ReadFile(filepath.Join(dir, marker))
	return err == nil && string(data) == digest && CheckTools(dir) == nil
}

// CheckTools applies the same required-tool contract to local and downloaded rootfs trees.
func CheckTools(dir string) error {
	for _, name := range required {
		entry := filepath.Join(dir, "bin", name)
		info, err := os.Lstat(entry)
		if err != nil || !info.Mode().IsRegular() || info.Mode()&0100 == 0 {
			return errors.New("rootfs 目录 " + dir + " 缺少可执行入口 bin/" + name)
		}
	}
	for _, name := range []string{"ainp_io.py", "ainp_io.js"} {
		info, err := os.Lstat(filepath.Join(dir, "lib", "ainp", name))
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0400 == 0 || info.Size() == 0 {
			return errors.New("rootfs 目录 " + dir + " 缺少可读模块 lib/ainp/" + name + "，请用新版构造脚本在新目录重建")
		}
	}
	return nil
}

func unpack(src io.Reader, stage string) error {
	gz, err := gzip.NewReader(src)
	if err != nil {
		return invalid
	}
	defer gz.Close()
	r := tar.NewReader(gz)
	var size int64
	for i := 0; i < 200000; i++ {
		h, err := r.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return invalid
		}
		name := strings.TrimSuffix(strings.TrimPrefix(h.Name, "./"), "/")
		if name == "" && h.Typeflag == tar.TypeDir {
			continue
		}
		if !fs.ValidPath(name) || name == "." || strings.Contains(name, "\\") || path.Clean(name) != name || name == marker {
			return invalid
		}
		dest := filepath.Join(stage, filepath.FromSlash(name))
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(dest, 0700); err != nil {
				return invalid
			}
		case tar.TypeReg:
			if h.Size < 0 || h.Size > maxExtracted-size {
				return invalid
			}
			size += h.Size
			if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
				return invalid
			}
			mode := os.FileMode(0600)
			if h.Mode&0111 != 0 {
				mode = 0700
			}
			out, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
			if err != nil {
				return invalid
			}
			_, err = io.CopyN(out, r, h.Size)
			closeErr := out.Close()
			if err != nil || closeErr != nil {
				return invalid
			}
		default:
			return invalid
		}
	}
	return invalid
}

func Ensure(ctx context.Context, root, rawURL, digest string) (string, error) {
	hash, err := hex.DecodeString(digest)
	if err != nil || len(hash) != sha256.Size || strings.ToLower(digest) != digest {
		return "", errors.New("请提供固定版本 rootfs 的 64 位小写 SHA256")
	}
	u, err := transport.URL(rawURL)
	if err != nil {
		return "", err
	}
	final := filepath.Join(root, digest)
	if validTree(final, digest) {
		return final, nil
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", invalid
	}
	stage, err := os.MkdirTemp(root, ".provision-")
	if err != nil {
		return "", invalid
	}
	defer os.RemoveAll(stage)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", invalid
	}
	resp, err := transport.Client(15 * time.Minute).Do(req)
	if err != nil {
		return "", errors.New("无法下载 rootfs，请检查 OSS 地址、内网连通性与授权后重试")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", errors.New("rootfs 下载被拒绝，请检查 OSS 对象版本与授权")
	}
	file, err := os.CreateTemp(root, ".download-")
	if err != nil {
		return "", invalid
	}
	defer os.Remove(file.Name())
	defer file.Close()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(file, h), io.LimitReader(resp.Body, maxDownload+1))
	if err != nil || n > maxDownload || hex.EncodeToString(h.Sum(nil)) != digest {
		return "", errors.New("rootfs SHA256 或大小校验失败，请核对不可变对象与摘要")
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		return "", invalid
	}
	if err = unpack(file, stage); err != nil || CheckTools(stage) != nil {
		return "", invalid
	}
	if err = os.WriteFile(filepath.Join(stage, marker), []byte(digest), 0400); err != nil {
		return "", invalid
	}
	if err = os.Rename(stage, final); err != nil && !validTree(final, digest) {
		return "", invalid
	}
	return final, nil
}
