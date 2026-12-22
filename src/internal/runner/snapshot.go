package runner

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/simtabi/local-ci/src/internal/gitx"
)

// Snapshot copies the project into dest so a run never executes against files an
// agent is still editing, and never writes into the user's checkout. In a git repo
// the file set is tracked + untracked-not-ignored; with staged it is exactly the
// index, which is what a commit would contain.
func Snapshot(root, dest string, staged bool) (int, error) {
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return 0, err
	}
	if gitx.IsRepo(root) {
		if staged {
			return stagedSnapshot(root, dest)
		}
		files, err := gitx.Files(root)
		if err != nil {
			return 0, err
		}
		n := 0
		for _, f := range files {
			if strings.HasPrefix(f, ".local-ci/") && !strings.HasPrefix(f, ".local-ci/recordings/") && f != ".local-ci/approvals.yml" {
				continue
			}
			ok, err := copyFile(filepath.Join(root, filepath.FromSlash(f)), filepath.Join(dest, filepath.FromSlash(f)))
			if err != nil {
				return n, err
			}
			if ok {
				n++
			}
		}
		return n, nil
	}
	n := 0
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		if d.IsDir() {
			switch d.Name() {
			case ".git", ".local-ci", "node_modules", "vendor", ".venv", "target", "dist", "build", "__pycache__":
				if rel != "." {
					return filepath.SkipDir
				}
			}
			return nil
		}
		ok, err := copyFile(p, filepath.Join(dest, rel))
		if ok {
			n++
		}
		return err
	})
	return n, err
}

// stagedSnapshot writes the index's version of the project into dest.
// checkout-index keeps paths from the top of the repository, so a project in a
// subdirectory is checked out beside dest first and then moved into place.
func stagedSnapshot(root, dest string) (int, error) {
	sub, err := gitx.Run(root, "rev-parse", "--show-prefix")
	if err != nil {
		return 0, err
	}
	to := dest
	if sub != "" {
		if to, err = os.MkdirTemp(filepath.Dir(dest), "index-"); err != nil {
			return 0, err
		}
		defer os.RemoveAll(to)
	}
	prefix := strings.TrimSuffix(filepath.ToSlash(to), "/") + "/"
	if _, err := gitx.Run(root, "checkout-index", "--all", "--force", "--prefix="+prefix); err != nil {
		return 0, err
	}
	n := 0
	err = filepath.WalkDir(to, func(_ string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			n++
		}
		return err
	})
	if err != nil || sub == "" || n == 0 {
		return n, err
	}
	if err := os.Remove(dest); err != nil {
		return 0, err
	}
	return n, os.Rename(filepath.Join(to, filepath.FromSlash(sub)), dest)
}

func copyFile(src, dst string) (bool, error) {
	fi, err := os.Lstat(src)
	if err != nil {
		return false, nil // deleted in the work tree but still listed; nothing to copy
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return false, err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(src)
		if err != nil {
			return false, err
		}
		return true, os.Symlink(target, dst)
	}
	if !fi.Mode().IsRegular() {
		return false, nil
	}
	in, err := os.Open(src)
	if err != nil {
		return false, err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, fi.Mode().Perm())
	if err != nil {
		return false, err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return false, err
	}
	return true, out.Close()
}

func tarDir(dir string) (io.Reader, error) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	err := filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		if rel == "." {
			return nil
		}
		link := ""
		if fi.Mode()&os.ModeSymlink != 0 {
			link, _ = os.Readlink(p)
		}
		h, err := tar.FileInfoHeader(fi, link)
		if err != nil {
			return err
		}
		h.Name = filepath.ToSlash(rel)
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		if fi.Mode().IsRegular() {
			f, err := os.Open(p)
			if err != nil {
				return err
			}
			_, err = io.Copy(tw, f)
			f.Close()
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return &buf, nil
}

// maxEntry bounds one file copied back from a guest.
const maxEntry = 1 << 30

func untar(r io.Reader, dest string) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		target := filepath.Join(dest, filepath.FromSlash(h.Name))
		root := filepath.Clean(dest)
		if target == root && h.Typeflag == tar.TypeDir {
			continue // the "./" entry `tar -C dir .` writes first is dest itself
		}
		if !strings.HasPrefix(target, root+string(os.PathSeparator)) {
			return fmt.Errorf("tar entry escapes destination: %s", h.Name)
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
			if err != nil {
				return err
			}
			n, err := io.Copy(f, io.LimitReader(tr, maxEntry))
			f.Close()
			if err == nil && n != h.Size {
				err = fmt.Errorf("%s is %d bytes; the limit for one file is %d", h.Name, h.Size, int64(maxEntry))
			}
			if err != nil {
				return err
			}
		}
	}
}
