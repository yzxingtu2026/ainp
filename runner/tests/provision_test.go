package tests

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/yzxingtu2026/ainp/runner/internal/provision"
)

func rootfs(t *testing.T, extra *tar.Header) []byte {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	w := tar.NewWriter(gz)
	for _, tool := range []string{"bin/python3", "bin/pip", "bin/node", "bin/npm", "bin/pnpm", "bin/git", "bin/curl", "lib/ainp/ainp_io.py", "lib/ainp/ainp_io.js"} {
		if err := w.WriteHeader(&tar.Header{Name: tool, Mode: 0755, Typeflag: tar.TypeReg, Size: 1}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte{0}); err != nil {
			t.Fatal(err)
		}
	}
	if extra != nil {
		if err := w.WriteHeader(extra); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestProvision(t *testing.T) {
	for _, tc := range []struct {
		name        string
		extra       *tar.Header
		invalidHash bool
	}{
		{"pinned", nil, false}, {"wrong-hash", nil, true},
		{"traversal", &tar.Header{Name: "../escape", Typeflag: tar.TypeReg}, false},
		{"link", &tar.Header{Name: "alias", Typeflag: tar.TypeSymlink, Linkname: "/etc"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := rootfs(t, tc.extra)
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.Write(data) }))
			defer server.Close()
			hash := fmt.Sprintf("%x", sha256.Sum256(data))
			if tc.invalidHash {
				hash = fmt.Sprintf("%064d", 0)
			}
			root := t.TempDir()
			dir, err := provision.Ensure(context.Background(), root, server.URL, hash)
			if tc.invalidHash || tc.extra != nil {
				if err == nil {
					t.Fatal("invalid rootfs accepted")
				}
				files, err := os.ReadDir(root)
				if err != nil || len(files) != 0 {
					t.Fatal("failed installation left partial state")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			server.Close()
			again, err := provision.Ensure(context.Background(), root, server.URL, hash)
			if err != nil || again != dir || calls.Load() != 1 {
				t.Fatal("cached immutable version was not reused")
			}
			for _, helper := range []string{"ainp_io.py", "ainp_io.js"} {
				path := filepath.Join(dir, "lib", "ainp", helper)
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if provision.CheckTools(dir) == nil {
					t.Fatal("missing helper accepted", helper)
				}
				if _, err := provision.Ensure(t.Context(), root, server.URL, hash); err == nil {
					t.Fatal("incomplete cache reused")
				}
				if err := os.WriteFile(path, []byte("module"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := provision.Ensure(context.Background(), t.TempDir(), server.URL, hash); err == nil {
				t.Fatal("cold offline startup accepted")
			}
		})
	}
}
