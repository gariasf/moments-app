package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

// The Library is the MP4 files at the top level of the Moments folder in Home
// (ADR-0002), each titled by its file's name.

type moment struct {
	Title      string    `json:"title"`
	Length     float64   `json:"length"`
	SourceName string    `json:"sourceName,omitempty"`
	Created    time.Time `json:"created"`
	SourcePath string    `json:"sourcePath,omitempty"`
	Start      float64   `json:"start"`
	End        float64   `json:"end"`
	Identity   string    `json:"identity,omitempty"`
	AudioTrack *int      `json:"audioTrack,omitempty"`
	inode      uint64
	stamp      madeFrom
	unread     bool
}

func listLibrary(requestContext context.Context, home *os.Root, data string) ([]moment, error) {
	entries, readError := fs.ReadDir(home.FS(), "Moments")
	if errors.Is(readError, fs.ErrNotExist) {
		return []moment{}, nil
	}
	if readError != nil {
		return nil, readError
	}
	library := []moment{}
	for _, entry := range entries {
		name := entry.Name()
		extension := filepath.Ext(name)
		if !isMoment(entry) {
			continue
		}
		info, infoError := entry.Info()
		if infoError != nil {
			continue
		}
		// Keyed on momentTags too, or Moments cached before a tag was added never show it.
		cacheName := fmt.Sprintf("library/%x.json", sha256.Sum256(fmt.Appendf(nil, "%q %d %d %s", name, info.Size(), info.ModTime().UnixNano(), momentTags)))
		var listed moment
		probedJSON, probeError := cached(data, cacheName, func() ([]byte, error) { return probeMoment(requestContext, home, name) })
		if probeError == nil {
			probeError = json.Unmarshal(probedJSON, &listed)
		}
		if probeError != nil {
			slog.Error("can't read a Moment", "name", name, "err", probeError)
		}
		listed.unread = probeError != nil
		listed.stamp = stampOf(info)
		listed.Title = strings.TrimSuffix(name, extension)
		if stat, isStat := info.Sys().(*syscall.Stat_t); isStat {
			listed.inode = stat.Ino
		}
		// A Source's name or path stands for the moments.* tags only a Save writes.
		if !listed.Created.IsZero() && (listed.SourceName != "" || listed.SourcePath != "") {
			listed.Identity = listed.Created.UTC().Format(identityLayout)
		}
		if listed.Created.IsZero() {
			listed.Created = info.ModTime().UTC()
		}
		library = append(library, listed)
	}
	slices.SortStableFunc(library, func(first, second moment) int { return second.Created.Compare(first.Created) })
	return library, nil
}

func isMoment(entry fs.DirEntry) bool {
	name := entry.Name()
	return !strings.HasPrefix(name, ".") && entry.Type().IsRegular() && strings.EqualFold(filepath.Ext(name), ".mp4")
}

func openMoment(home *os.Root, title string) (*os.File, error) {
	path, findError := findMoment(home, title)
	if findError != nil {
		return nil, findError
	}
	return home.Open(path)
}

func findMoment(home *os.Root, title string) (string, error) {
	entries, readError := fs.ReadDir(home.FS(), "Moments")
	if readError != nil {
		return "", readError
	}
	for _, entry := range entries {
		if name := entry.Name(); isMoment(entry) && strings.TrimSuffix(name, filepath.Ext(name)) == title {
			return filepath.Join("Moments", name), nil
		}
	}
	return "", fs.ErrNotExist
}

func renameMoment(requestContext context.Context, home *os.Root, title, asked string) (string, error) {
	path, findError := findMoment(home, title)
	if findError != nil {
		return "", findError
	}
	wanted := cleanTitle(asked)
	if wanted == "" {
		var probed moment
		if probedJSON, probeError := probeMoment(requestContext, home, filepath.Base(path)); probeError == nil {
			json.Unmarshal(probedJSON, &probed)
		}
		if probed.SourceName != "" {
			wanted = cleanTitle(prefill(probed.SourceName, probed.Start))
		}
	}
	if wanted == "" || fitTitle(wanted, 0) == title {
		return title, nil
	}
	renamed, placeError := place(filepath.Join(home.Name(), path), wanted, ".mp4")
	if placeError != nil {
		// Unwrapped, so the error the page shows names no path on the server.
		return "", fmt.Errorf("can't rename %q: %w", title, cmp.Or(errors.Unwrap(placeError), placeError))
	}
	return renamed, nil
}

func deleteMoment(home *os.Root, data, title string) error {
	path, findError := findMoment(home, title)
	if findError != nil {
		return findError
	}
	info, statError := home.Stat(path)
	if statError != nil {
		return statError
	}
	if removeError := home.Remove(path); removeError != nil {
		return removeError
	}
	os.Remove(filepath.Join(data, "cache", posterName(info)))
	return nil
}

// Keyed without the file's name, so a Moment renamed keeps its poster.
func posterName(info fs.FileInfo) string {
	return fmt.Sprintf("posters/%x.jpg", sha256.Sum256(fmt.Appendf(nil, "%d %d", info.Size(), info.ModTime().UnixNano())))
}

const identityLayout = "2006-01-02T15:04:05.000000Z"

const momentTags = "creation_time,moments.source_name,moments.source_path,moments.start,moments.end,moments.audio_track"

func probeMoment(probeContext context.Context, home *os.Root, name string) ([]byte, error) {
	file, failure := home.Open(filepath.Join("Moments", name))
	if failure != nil {
		return nil, failure
	}
	defer file.Close()
	var output bytes.Buffer
	command := exec.CommandContext(probeContext, "ffprobe", "-v", "error", "-of", "json",
		"-show_entries", "format=duration:format_tags="+momentTags, input)
	command.ExtraFiles, command.Stdout = []*os.File{file}, &output
	if failure := runFFmpeg(command); failure != nil {
		return nil, failure
	}
	var probed struct {
		Format struct {
			Duration float64           `json:"duration,string"`
			Tags     map[string]string `json:"tags"`
		} `json:"format"`
	}
	if failure := json.Unmarshal(output.Bytes(), &probed); failure != nil {
		return nil, fmt.Errorf("reading ffprobe: %w", failure)
	}
	tags := probed.Format.Tags
	probedMoment := moment{Length: probed.Format.Duration, SourceName: tags["moments.source_name"], SourcePath: tags["moments.source_path"]}
	probedMoment.Created, _ = time.Parse(time.RFC3339Nano, tags["creation_time"])
	probedMoment.Start, _ = strconv.ParseFloat(tags["moments.start"], 64)
	probedMoment.End, _ = strconv.ParseFloat(tags["moments.end"], 64)
	if track, parseError := strconv.Atoi(tags["moments.audio_track"]); parseError == nil {
		probedMoment.AudioTrack = &track
	}
	return json.Marshal(probedMoment)
}

// maxName is the most bytes a file's name takes, ext4's.
const maxName = 255

// cleanTitle makes t a title a Moment's file can be named after, and the
// Library shows: / is replaced, as yt-dlp replaces it in MeTube's file names,
// control characters become spaces, and leading dots, which would hide it, and
// spaces around it go.
func cleanTitle(t string) string {
	t = strings.Map(func(r rune) rune {
		switch {
		case r == '/':
			return '⧸'
		case unicode.IsControl(r):
			return ' '
		}
		return r
	}, t)
	t = strings.TrimLeftFunc(t, func(r rune) bool { return r == '.' || unicode.IsSpace(r) })
	return strings.TrimRightFunc(t, unicode.IsSpace)
}

// prefill is the title of a Moment of the Source named name, from start in
// seconds of its own time, when the owner gives it none: the name and the
// start, as Severance S02E07 · 12:34 (web/src/marks.ts).
func prefill(name string, start float64) string {
	s := int(max(start, 0))
	if s < 3600 {
		return fmt.Sprintf("%s · %d:%02d", name, s/60, s%60)
	}
	return fmt.Sprintf("%s · %d:%02d:%02d", name, s/3600, s/60%60, s%60)
}

// Held while placing: os.Rename replaces a file already there.
var placing sync.Mutex

// place renames the file at from, in the folder it's in, to title with the
// extension after it, title cut to fit a file's name, with " (2)", " (3)" and
// so on after it when the name is taken, and returns the title it took.
func place(from, title, extension string) (string, error) {
	placing.Lock()
	defer placing.Unlock()
	for attempt := 1; ; attempt++ {
		suffix := ""
		if attempt > 1 {
			suffix = fmt.Sprintf(" (%d)", attempt)
		}
		name := fit(title, maxName-len(suffix)-len(extension)) + suffix
		candidate := filepath.Join(filepath.Dir(from), name+extension)
		switch _, statError := os.Lstat(candidate); {
		case errors.Is(statError, fs.ErrNotExist):
			return name, os.Rename(from, candidate)
		case statError != nil:
			return "", statError
		}
	}
}

func fitTitle(title string, suffixBytes int) string {
	return fit(title, maxName-suffixBytes-len(".mp4"))
}

// fit cuts s to n bytes at most, between characters, and drops the spaces it
// leaves at its end.
func fit(s string, n int) string {
	for len(s) > n {
		_, size := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-size]
	}
	return strings.TrimRightFunc(s, unicode.IsSpace)
}
