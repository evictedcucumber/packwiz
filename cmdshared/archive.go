package cmdshared

import (
	"archive/zip"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/evictedcucumber/packwiz/core"
	"github.com/evictedcucumber/packwiz/internal/ui"
)

// Archive is where exported files are put, each by its path in it with forward slashes: a zip, or a folder.
type Archive interface {
	Add(name string, content io.Reader) error
}

// ZipArchive puts files in a zip. Each name must stay inside the archive and is in it only once: a zip with two entries
// of a name is read differently by different tools.
type ZipArchive struct {
	*zip.Writer
	names map[string]bool
}

// NewZipArchive is a ZipArchive that writes to w.
func NewZipArchive(w *zip.Writer) *ZipArchive {
	return &ZipArchive{Writer: w, names: map[string]bool{}}
}

// reserve checks that name can be a new entry, and takes it.
func (z *ZipArchive) reserve(name string) error {
	if !core.IsLocalSlashPath(name) {
		return fmt.Errorf("%s is outside the archive", ui.Printable(name))
	}
	if z.names[name] {
		return fmt.Errorf("%s is in the archive twice", ui.Printable(name))
	}
	z.names[name] = true
	return nil
}

func (z *ZipArchive) Add(name string, content io.Reader) error {
	if err := z.reserve(name); err != nil {
		return err
	}
	file, err := z.Create(name)
	if err != nil {
		return err
	}
	_, err = io.Copy(file, content)
	return err
}

// AddMode is Add with the file's permissions given, such as 0o755 for a script that is to be run once it is unzipped.
func (z *ZipArchive) AddMode(name string, content io.Reader, mode fs.FileMode) error {
	if err := z.reserve(name); err != nil {
		return err
	}
	header := &zip.FileHeader{Name: name, Method: zip.Deflate}
	header.SetMode(mode)
	file, err := z.CreateHeader(header)
	if err != nil {
		return err
	}
	_, err = io.Copy(file, content)
	return err
}

// DirArchive puts files in a folder, replacing existing ones by renaming so a process holding the old file keeps it.
type DirArchive struct {
	Root  string
	Added map[string]bool
}

// NewDirArchive is a DirArchive that puts files in root.
func NewDirArchive(root string) *DirArchive {
	return &DirArchive{Root: root, Added: map[string]bool{}}
}

func (d *DirArchive) Add(name string, content io.Reader) error {
	if !core.IsLocalSlashPath(name) {
		return fmt.Errorf("%s is outside the folder", ui.Printable(name))
	}
	dest := filepath.Join(d.Root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".packwiz-*")
	if err != nil {
		return err
	}
	if _, err = io.Copy(tmp, content); err == nil {
		err = tmp.Close()
	} else {
		_ = tmp.Close()
	}
	if err == nil {
		err = os.Rename(tmp.Name(), dest)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	d.Added[name] = true
	return nil
}
