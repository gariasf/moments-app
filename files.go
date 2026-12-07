package main

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// ponytail: never shrinks, a few MB a Source at most; delete the oldest if app data grows.
func cached(data, name string, build func() ([]byte, error)) ([]byte, error) {
	file := filepath.Join(data, "cache", name)
	if kept, readError := os.ReadFile(file); readError == nil {
		return kept, nil
	}
	built, buildError := build()
	if buildError != nil {
		return nil, buildError
	}
	if writeError := writeWhole(file, built); writeError != nil {
		slog.Error("can't cache", "file", file, "err", writeError)
	}
	return built, nil
}

func writeWhole(file string, contents []byte) error {
	folder := filepath.Dir(file)
	if failure := os.MkdirAll(folder, 0o755); failure != nil {
		return failure
	}
	temporary, failure := os.CreateTemp(folder, ".writing-*")
	if failure != nil {
		return failure
	}
	defer os.Remove(temporary.Name())
	_, failure = temporary.Write(contents)
	if failure := errors.Join(failure, temporary.Sync(), temporary.Close()); failure != nil {
		return failure
	}
	if failure := os.Rename(temporary.Name(), file); failure != nil {
		return failure
	}
	syncFolderOf(file)
	return nil
}

func syncToDisk(path string) error {
	opened, failure := os.Open(path)
	if failure != nil {
		return failure
	}
	return errors.Join(opened.Sync(), opened.Close())
}

// Logs, not fails: the file is in place, and a caller told otherwise would undo or redo it.
func syncFolderOf(renamed string) {
	if failure := syncToDisk(filepath.Dir(renamed)); failure != nil {
		slog.Error("can't sync a folder", "path", filepath.Dir(renamed), "err", failure)
	}
}

func removeHalfWritten(folder, prefix string) {
	entries, readError := os.ReadDir(folder)
	if readError != nil {
		slog.Error("can't clean up", "folder", folder, "err", readError)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), prefix) {
			if removeError := os.Remove(filepath.Join(folder, entry.Name())); removeError != nil {
				slog.Error("can't remove a half-written file", "err", removeError)
			}
		}
	}
}

const maxNameBytes = 255

// Held while placing: os.Rename replaces a file already there.
var placing sync.Mutex

func place(from, title, extension string) (string, error) {
	placing.Lock()
	defer placing.Unlock()
	entries, readError := os.ReadDir(filepath.Dir(from))
	if readError != nil {
		return "", readError
	}
	for attempt := 1; ; attempt++ {
		suffix := ""
		if attempt > 1 {
			suffix = fmt.Sprintf(" (%d)", attempt)
		}
		name := fit(title, maxNameBytes-len(suffix)-len(extension)) + suffix
		if slices.ContainsFunc(entries, func(entry fs.DirEntry) bool {
			entryExtension, found := strings.CutPrefix(entry.Name(), name)
			return found && strings.EqualFold(entryExtension, extension)
		}) {
			continue
		}
		candidate := filepath.Join(filepath.Dir(from), name+extension)
		if failure := os.Rename(from, candidate); failure != nil {
			return name, failure
		}
		syncFolderOf(candidate)
		return name, nil
	}
}

func fit(text string, maxBytes int) string {
	for len(text) > maxBytes {
		_, runeBytes := utf8.DecodeLastRuneInString(text)
		text = text[:len(text)-runeBytes]
	}
	return strings.TrimRightFunc(text, unicode.IsSpace)
}
