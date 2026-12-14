package core

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/evictedcucumber/packwiz/internal/notice"
)

// IndexFiles are stored as a map of path -> (indexFile or alias -> indexFile)
// The latter is used for multiple copies with the same path but different alias
type IndexFiles map[string]IndexPathHolder

type IndexPathHolder interface {
	updateHash(hash string, format string)
	markFound()
	markMetaFile()
	markedFound() bool
	IsMetaFile() bool
}

// indexFile is a file in the index
type indexFile struct {
	// Files are stored in forward-slash format relative to the index file
	File       string `toml:"file"`
	Hash       string `toml:"hash,omitempty"`
	HashFormat string `toml:"hash-format,omitempty"`
	Alias      string `toml:"alias,omitempty"`
	MetaFile   bool   `toml:"metafile,omitempty"` // True when it is a .toml metadata file
	Preserve   bool   `toml:"preserve,omitempty"` // Don't overwrite the file when updating
	fileFound  bool
}

func (i *indexFile) updateHash(hash string, format string) {
	i.Hash = hash
	i.HashFormat = format
}

func (i *indexFile) markFound() {
	i.fileFound = true
}

func (i *indexFile) markMetaFile() {
	i.MetaFile = true
}

func (i *indexFile) markedFound() bool {
	return i.fileFound
}

func (i *indexFile) IsMetaFile() bool {
	return i.MetaFile
}

type indexFileMultipleAlias map[string]indexFile

func (i *indexFileMultipleAlias) updateHash(hash string, format string) {
	for k, v := range *i {
		v.updateHash(hash, format)
		(*i)[k] = v // Can't mutate map value in place
	}
}

func (i *indexFileMultipleAlias) markFound() {
	for k, v := range *i {
		v.markFound()
		(*i)[k] = v // Can't mutate map value in place
	}
}

func (i *indexFileMultipleAlias) markMetaFile() {
	for k, v := range *i {
		v.markMetaFile()
		(*i)[k] = v // Can't mutate map value in place
	}
}

func (i *indexFileMultipleAlias) markedFound() bool {
	for _, v := range *i {
		return v.markedFound()
	}
	panic("No entries in indexFileMultipleAlias")
}

func (i *indexFileMultipleAlias) IsMetaFile() bool {
	for _, v := range *i {
		return v.MetaFile
	}
	panic("No entries in indexFileMultipleAlias")
}

// updateFileEntry updates the hash of a file and marks as found; adding it if it doesn't exist
// This also sets metafile if markAsMetaFile is set
// This updates all existing aliased variants of a file, but doesn't create new ones
func (f *IndexFiles) updateFileEntry(path string, format string, hash string, markAsMetaFile bool) {
	if *f == nil {
		*f = make(IndexFiles)
	}
	file, found := (*f)[path]
	if found {
		file.markFound()
		file.updateHash(hash, format)
		if markAsMetaFile {
			file.markMetaFile()
		}
		// (don't do anything if markAsMetaFile is false - don't reset metafile status of existing metafiles)
	} else {
		newFile := indexFile{
			File:       path,
			Hash:       hash,
			HashFormat: format,
			MetaFile:   markAsMetaFile,
			fileFound:  true,
		}
		(*f)[path] = &newFile
	}
}

type indexFilesTomlRepresentation []indexFile

// toMemoryRep converts the TOML representation of IndexFiles to that used in memory.
// The TOML libraries can't serialise IndexFiles directly, hence the converters. It fails on a path that isn't local
// to the pack, which would make a file outside it a file of the pack.
func (rep indexFilesTomlRepresentation) toMemoryRep() (IndexFiles, error) {
	out := make(IndexFiles)
	for _, v := range rep {
		v := v // Narrow scope of loop variable
		if !IsLocalSlashPath(v.File) {
			return nil, fmt.Errorf("the index lists the file %q, which is not a path inside the pack (it must be relative, written with forward slashes, and without \"..\")", v.File)
		}
		v.File = path.Clean(v.File)
		v.Alias = path.Clean(v.Alias)
		// path.Clean converts "" into "." - undo this for Alias as we use omitempty
		if v.Alias == "." {
			v.Alias = ""
		}
		if existing, ok := out[v.File]; ok {
			if existingFile, ok := existing.(*indexFile); ok {
				if v.Alias == existingFile.Alias {
					warnDuplicate(v)
					out[v.File] = &v
				} else {
					m := make(indexFileMultipleAlias)
					m[existingFile.Alias] = *existingFile
					m[v.Alias] = v
					out[v.File] = &m
				}
			} else if existingMap, ok := existing.(*indexFileMultipleAlias); ok {
				if _, repeated := (*existingMap)[v.Alias]; repeated {
					warnDuplicate(v)
				}
				(*existingMap)[v.Alias] = v
			} else {
				panic("Unknown type in IndexFiles")
			}
		} else {
			out[v.File] = &v
		}
	}

	return out, nil
}

// warnDuplicate says that the index has an entry twice, of which the later is used
func warnDuplicate(file indexFile) {
	notice.Warnf("The index lists %s more than once; using the last entry", file.File)
}

// toTomlRep converts the in-memory representation of IndexFiles to that used in TOML
func (f *IndexFiles) toTomlRep() indexFilesTomlRepresentation {
	rep := make(indexFilesTomlRepresentation, 0, len(*f))
	for _, v := range *f {
		if file, ok := v.(*indexFile); ok {
			rep = append(rep, *file)
		} else if file, ok := v.(*indexFileMultipleAlias); ok {
			for _, alias := range *file {
				rep = append(rep, alias)
			}
		} else {
			panic("Unknown type in IndexFiles")
		}
	}

	slices.SortFunc(rep, func(a indexFile, b indexFile) int {
		if a.File == b.File {
			return strings.Compare(a.Alias, b.Alias)
		} else {
			return strings.Compare(a.File, b.File)
		}
	})

	return rep
}
