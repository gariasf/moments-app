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
	"syscall"
	"time"
	"unicode"
)

type moment struct {
	Title         string    `json:"title"`
	LengthSeconds float64   `json:"length"`
	SourceName    string    `json:"sourceName,omitempty"`
	Created       time.Time `json:"created"`
	SourcePath    string    `json:"sourcePath,omitempty"`
	Start         float64   `json:"start"`
	End           float64   `json:"end"`
	Identity      string    `json:"identity,omitempty"`
	AudioTrack    *int      `json:"audioTrack,omitempty"`
	inode         uint64
	stamp         madeFrom
	unread        bool
	file          string
}

type madeFrom struct {
	SizeBytes int64     `json:"sizeBytes"`
	Modified  time.Time `json:"modified"`
}

func stampOf(info fs.FileInfo) madeFrom {
	return madeFrom{info.Size(), info.ModTime().UTC()}
}

func (stamp madeFrom) matches(other madeFrom) bool {
	return stamp.SizeBytes == other.SizeBytes && stamp.Modified.Equal(other.Modified)
}

// Entries already cached hold these names: a renamed one lists every Moment without it.
type cachedMoment struct {
	LengthSeconds float64   `json:"length"`
	SourceName    string    `json:"sourceName,omitempty"`
	Created       time.Time `json:"created"`
	SourcePath    string    `json:"sourcePath,omitempty"`
	Start         float64   `json:"start"`
	End           float64   `json:"end"`
	AudioTrack    *int      `json:"audioTrack,omitempty"`
}

func listLibrary(callContext context.Context, home *os.Root, data string) ([]moment, error) {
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
		var probed cachedMoment
		probedJSON, probeError := cached(data, cacheName, func() ([]byte, error) { return probeMoment(callContext, home, name) })
		if probeError == nil {
			probeError = json.Unmarshal(probedJSON, &probed)
		}
		if probeError != nil {
			slog.Error("can't read a Moment", "name", name, "err", probeError)
		}
		listed := moment{LengthSeconds: probed.LengthSeconds, SourceName: probed.SourceName, Created: probed.Created, SourcePath: probed.SourcePath,
			Start: probed.Start, End: probed.End, AudioTrack: probed.AudioTrack}
		listed.unread = probeError != nil
		listed.stamp = stampOf(info)
		listed.file = name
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

var errNoMoment = errors.New("no such Moment: it may have been renamed or deleted in Files")

func listedMoment(callContext context.Context, home *os.Root, data, title string) (moment, string, error) {
	library, listError := listLibrary(callContext, home, data)
	if listError != nil {
		return moment{}, "", listError
	}
	return titledIn(library, title)
}

func titledIn(library []moment, title string) (moment, string, error) {
	index := slices.IndexFunc(library, func(listed moment) bool { return listed.Title == title })
	if index < 0 {
		return moment{}, "", errNoMoment
	}
	return library[index], filepath.Join("Moments", library[index].file), nil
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
	return "", errNoMoment
}

func renameMoment(callContext context.Context, home *os.Root, title, asked string) (string, error) {
	path, findError := findMoment(home, title)
	if findError != nil {
		return "", findError
	}
	wanted := cleanTitle(asked)
	if wanted == "" {
		var probed cachedMoment
		if probedJSON, probeError := probeMoment(callContext, home, filepath.Base(path)); probeError == nil {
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

func deleteMoment(home *os.Root, data string, listed moment) error {
	path := filepath.Join("Moments", listed.file)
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

func momentPoster(callContext context.Context, home *os.Root, data, title string) ([]byte, error) {
	file, openError := openMoment(home, title)
	if openError != nil {
		return nil, unopened{openError}
	}
	defer file.Close()
	info, statError := file.Stat()
	if statError != nil {
		return nil, statError
	}
	return cached(data, posterName(info), func() ([]byte, error) { return grabFrame(callContext, file, 0, 640) })
}

const identityLayout = "2006-01-02T15:04:05.000000Z"

const momentTags = "creation_time,moments.source_name,moments.source_path,moments.start,moments.end,moments.audio_track"

func probeMoment(callContext context.Context, home *os.Root, name string) ([]byte, error) {
	file, failure := home.Open(filepath.Join("Moments", name))
	if failure != nil {
		return nil, failure
	}
	defer file.Close()
	var output bytes.Buffer
	command := exec.CommandContext(callContext, "ffprobe", "-v", "error", "-of", "json",
		"-show_entries", "format=duration:format_tags="+momentTags, input)
	command.ExtraFiles, command.Stdout = []*os.File{file}, &output
	if failure := runFFmpeg(command); failure != nil {
		return nil, failure
	}
	var probed struct {
		Format struct {
			DurationSeconds float64           `json:"duration,string"`
			Tags            map[string]string `json:"tags"`
		} `json:"format"`
	}
	if failure := json.Unmarshal(output.Bytes(), &probed); failure != nil {
		return nil, fmt.Errorf("reading ffprobe: %w", failure)
	}
	tags := probed.Format.Tags
	probedMoment := cachedMoment{LengthSeconds: probed.Format.DurationSeconds, SourceName: tags["moments.source_name"], SourcePath: tags["moments.source_path"]}
	probedMoment.Created, _ = time.Parse(time.RFC3339Nano, tags["creation_time"])
	probedMoment.Start, _ = strconv.ParseFloat(tags["moments.start"], 64)
	probedMoment.End, _ = strconv.ParseFloat(tags["moments.end"], 64)
	if track, parseError := strconv.Atoi(tags["moments.audio_track"]); parseError == nil {
		probedMoment.AudioTrack = &track
	}
	return json.Marshal(probedMoment)
}

func cleanTitle(title string) string {
	title = strings.Map(func(character rune) rune {
		switch {
		case character == '/':
			return '⧸'
		case unicode.IsControl(character):
			return ' '
		}
		return character
	}, title)
	title = strings.TrimLeftFunc(title, func(character rune) bool { return character == '.' || unicode.IsSpace(character) })
	return strings.TrimRightFunc(title, unicode.IsSpace)
}

// Must give what prefill in web/src/marks.ts gives.
func prefill(name string, start float64) string {
	seconds := int(max(start, 0))
	if seconds < 3600 {
		return fmt.Sprintf("%s · %d:%02d", name, seconds/60, seconds%60)
	}
	return fmt.Sprintf("%s · %d:%02d:%02d", name, seconds/3600, seconds/60%60, seconds%60)
}

func fitTitle(title string, suffixBytes int) string {
	return fit(title, maxNameBytes-suffixBytes-len(".mp4"))
}
