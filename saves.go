package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// A save is a Moment on its way into the Library, from pressing Save in the
// Trimmer until its file is in the Moments folder, as GET /api/saves lists it.
type save struct {
	ID    int     `json:"id"`
	Path  string  `json:"path"`  // the Source's, as the page sends it
	Start float64 `json:"start"` // the marks, in seconds of the Source's own time
	End   float64 `json:"end"`
	// The audio track, counted from 0 in the probe's list (media.go); nil for
	// the Source's default.
	Audio    *int   `json:"audio,omitempty"`
	Title    string `json:"title"`           // as the owner gave it (library.go)
	State    string `json:"state"`           // waiting, saving or failed
	Error    string `json:"error,omitempty"` // why it failed
	Percent  int    `json:"percent,omitempty"`
	Replaces string `json:"replaces,omitempty"`
	Inode    uint64 `json:"inode,omitempty"`
	Share    string `json:"-"`
}

// saves holds the Saves not yet done, in the order they were made, and saves
// them one at a time, which leaves the Umbrel's other cores to the Trimmer.
// It keeps them in saves.json too, so they outlast a restart.
type saves struct {
	mu       sync.Mutex
	list     []save
	last     int           // the latest Save's ID
	wake     chan struct{} // tells the worker a Save is waiting
	file     string
	makeCopy func(save)
	replaced func()
}

// newSaves starts the worker that saves Moments from the Sources in home into
// its Moments folder, beginning with those kept in the app data folder data.
// A Save runs on its own, whether the page that made it stays open or not.
func newSaves(home *os.Root, data string) (*saves, error) {
	line := &saves{wake: make(chan struct{}, 1), file: filepath.Join(data, "saves.json")}
	kept, readError := os.ReadFile(line.file)
	if readError != nil && !errors.Is(readError, fs.ErrNotExist) {
		return nil, readError
	}
	if readError == nil {
		if decodeError := json.Unmarshal(kept, &line.list); decodeError != nil {
			slog.Error("can't read the Saves kept, so they're set aside", "file", line.file+".unreadable", "err", decodeError)
			line.list = nil
			if renameError := os.Rename(line.file, line.file+".unreadable"); renameError != nil {
				return nil, renameError
			}
		}
	}
	for i := range line.list {
		if line.list[i].State == "saving" { // the one a stop interrupted starts over
			line.list[i].State, line.list[i].Percent = "waiting", 0
		}
		line.last = max(line.last, line.list[i].ID)
	}
	removeHalfWritten(filepath.Join(home.Name(), "Moments"), ".saving-")
	go func() {
		for range line.wake {
			for pending, found := line.next(); found; pending, found = line.next() {
				if pending.Share != "" {
					line.makeCopy(pending)
					line.finish(pending.ID, "")
					continue
				}
				step, saveError := saveMoment(context.Background(), home, data, pending, func(percent int) { line.progress(pending.ID, percent) })
				failure := ""
				if saveError != nil {
					slog.Error("save failed", "path", pending.Path, "title", pending.Title, "step", step, "err", saveError)
					lines := strings.Split(strings.TrimSpace(saveError.Error()), "\n")
					failure = step + " failed: " + lines[len(lines)-1]
				}
				line.finish(pending.ID, failure)
				if pending.Replaces != "" && failure == "" {
					line.mu.Lock()
					replaced := line.replaced
					line.mu.Unlock()
					if replaced != nil {
						replaced()
					}
				}
			}
		}
	}()
	line.poke()
	return line, nil
}

// removeHalfWritten removes the half-written files a stop left in folder,
// those whose names start with prefix, and none of the other dotfiles there,
// such as .DS_Store.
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

// keep rewrites saves.json whole with the Saves listed. ss.mu is held.
//
// Fields are only ever added to a save, so that the release before can read it.
func (ss *saves) keep() {
	encoded, _ := json.Marshal(onlySaves(ss.list)) // a save always marshals
	if writeError := writeWhole(ss.file, encoded); writeError != nil {
		slog.Error("can't keep the Saves", "file", ss.file, "err", writeError)
	}
}

// add puts planned at the back of the line, and returns it as listed.
func (ss *saves) add(planned save) save {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	return ss.appendSave(planned)
}

// appendSave is add with ss.mu held.
func (ss *saves) appendSave(planned save) save {
	// By the millisecond it's made, so an ID a page holds from before a
	// restart is never another Save's.
	ss.last = max(int(time.Now().UnixMilli()), ss.last+1)
	planned.ID, planned.State, planned.Error = ss.last, "waiting", ""
	ss.list = append(ss.list, planned)
	ss.keep()
	ss.poke()
	return planned
}

func (ss *saves) poke() {
	select {
	case ss.wake <- struct{}{}:
	default: // the worker was told already
	}
}

var (
	errNoSave    = errors.New("no such Save")
	errNotFailed = errors.New("the Save hasn't failed")
)

func (ss *saves) indexOf(id int) int {
	return slices.IndexFunc(ss.list, func(listed save) bool { return listed.ID == id })
}

func (ss *saves) findFailed(id int) (int, error) {
	index := ss.indexOf(id)
	if index < 0 {
		return index, errNoSave
	}
	if ss.list[index].State != "failed" {
		return index, errNotFailed
	}
	return index, nil
}

func (ss *saves) retry(id int) (save, error) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	index, err := ss.findFailed(id)
	if err != nil {
		return save{}, err
	}
	retried := ss.list[index]
	retried.State, retried.Error = "waiting", ""
	ss.list = append(slices.Delete(ss.list, index, index+1), retried)
	ss.keep()
	ss.poke()
	return retried, nil
}

func (ss *saves) dismiss(id int) error {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	index, err := ss.findFailed(id)
	if err == nil {
		ss.list = slices.Delete(ss.list, index, index+1)
		ss.keep()
	}
	return err
}

var errSourceNeeded = errors.New("a Save from this Source is waiting, saving or failed, and a retry needs the Source")

// act runs with ss.mu held.
func (ss *saves) unless(holds func(save) bool, refusal error, act func() error) error {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	if slices.ContainsFunc(ss.list, holds) {
		return refusal
	}
	return act()
}

// all lists the Saves not yet done, in the order they were made.
func (ss *saves) all() []save {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	return onlySaves(ss.list)
}

func (ss *saves) retrimming() map[string]bool {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	identities := map[string]bool{}
	for _, listed := range ss.list {
		if listed.Replaces != "" && listed.State != "failed" {
			identities[listed.Replaces] = true
		}
	}
	return identities
}

func onlySaves(list []save) []save {
	return slices.DeleteFunc(slices.Clone(list), func(listed save) bool { return listed.Share != "" })
}

// next starts the first Save waiting, if there's one.
func (ss *saves) next() (save, bool) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	i := slices.IndexFunc(ss.list, func(s save) bool { return s.State == "waiting" })
	if i < 0 {
		return save{}, false
	}
	ss.list[i].State, ss.list[i].Percent = "saving", 0
	ss.keep()
	return ss.list[i], true
}

func (ss *saves) progress(id, percent int) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	if index := ss.indexOf(id); index >= 0 {
		ss.list[index].Percent = percent
	}
}

// finish ends the Save numbered id: it's done once its Moment is in the
// Library, or else failed, saying why.
func (ss *saves) finish(id int, failure string) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	defer ss.keep()
	index := ss.indexOf(id)
	if failure == "" {
		ss.list = slices.Delete(ss.list, index, index+1)
		return
	}
	ss.list[index].State, ss.list[index].Error = "failed", failure
}

// saveMoment cuts the Moment planned from its Source, in home or in Uploads in
// the app data folder data, into the Moments folder, as a dotfile until it's
// whole, which the Library ignores, then puts it in place under its title
// (library.go). A rename across two mounts isn't atomic, so the dotfile is in
// the Moments folder itself.
func saveMoment(saveContext context.Context, home *os.Root, data string, planned save, progress func(percent int)) (step string, failure error) {
	var replaced moment
	cutFrom := planned.Path
	if planned.Replaces != "" {
		replaced, cutFrom, failure = checkRetrim(saveContext, home, data, planned)
		if failure != nil {
			return "Open", failure
		}
	}
	opened, failure := sourceFile(home, data, cutFrom)
	if failure != nil {
		return "Open", failure
	}
	defer opened.Close()
	probed, failure := readSource(saveContext, opened)
	if failure != nil {
		return "Read", failure
	}
	if planned.Audio != nil {
		if *planned.Audio >= len(probed.tracks) { // the Source was replaced since
			return "Read", errors.New("the audio track chosen is gone")
		}
		probed.audio = &probed.tracks[*planned.Audio]
	} else if planned.Replaces != "" && cutFrom == replaced.SourcePath {
		probed.audio = nil
	}
	// FFmpeg makes it as any file in Home is made, rather than the owner's
	// alone, as a temporary file is.
	dotfile := filepath.Join(home.Name(), "Moments", fmt.Sprintf(".saving-%d.mp4", planned.ID))
	defer os.Remove(dotfile) // nothing to remove once placed
	origin := replaced
	if planned.Replaces == "" {
		origin = moment{SourceName: sourceName(home.FS(), planned.Path), SourcePath: planned.Path, Created: time.Now()}
		if probed.audio != nil {
			track := slices.IndexFunc(probed.tracks, func(track probedStream) bool { return track.Index == probed.audio.Index })
			origin.AudioTrack = &track
		}
	} else if cutFrom == replaced.SourcePath {
		origin.Start = 0
	}
	start, lastFrame, failure := cutMoment(saveContext, opened, probed, origin, planned.Start, planned.End, dotfile, progress)
	if failure != nil {
		return "Write", failure
	}
	if failure := checkSave(saveContext, dotfile, lastFrame-start, probed.video.frameLength()); failure != nil {
		return "Check", failure
	}
	if planned.Replaces != "" {
		return "Move", replaceMoment(saveContext, home, data, dotfile, planned)
	}
	_, failure = place(dotfile, cmp.Or(cleanTitle(planned.Title), cleanTitle(prefill(origin.SourceName, start))), ".mp4")
	return "Move", failure
}

var checkSave = checkMoment
