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
	"runtime/debug"
	"slices"
	"sync"
	"time"
)

type saveState string

const (
	saveWaiting saveState = "waiting"
	saveSaving  saveState = "saving"
	saveFailed  saveState = "failed"
)

// Fields are only ever added, so the release before can read saves.json.
type save struct {
	ID       int       `json:"id"`
	Path     string    `json:"path"`
	Start    float64   `json:"start"`
	End      float64   `json:"end"`
	Audio    *int      `json:"audio,omitempty"`
	Title    string    `json:"title"`
	State    saveState `json:"state"`
	Error    string    `json:"error,omitempty"`
	Percent  int       `json:"percent,omitempty"`
	Replaces string    `json:"replaces,omitempty"`
	Inode    uint64    `json:"inode,omitempty"`
}

// One worker: ADR-0004 needs Saves to run one at a time.
type saves struct {
	mutex  sync.Mutex
	list   []save
	turns  []func()
	lastID int
	wake   chan struct{}
	file   string
	home   *os.Root
	data   string
	// Set before start, never while the worker runs.
	replaced func()
}

func newSaves(home *os.Root, data string) (*saves, error) {
	line := &saves{wake: make(chan struct{}, 1), file: filepath.Join(data, "saves.json"), home: home, data: data}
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
	for index := range line.list {
		if line.list[index].State == saveSaving {
			line.list[index].State, line.list[index].Percent = saveWaiting, 0
		}
		if line.list[index].State == saveWaiting {
			line.queueSave(line.list[index].ID)
		}
		line.lastID = max(line.lastID, line.list[index].ID)
	}
	removeHalfWritten(filepath.Join(home.Name(), "Moments"), ".saving-")
	return line, nil
}

func (line *saves) start() {
	go func() {
		for range line.wake {
			for turn := line.nextTurn(); turn != nil; turn = line.nextTurn() {
				turn()
			}
		}
	}()
}

// Called with sharing.mutex held, so nothing holding line.mutex may call into shares.
func (line *saves) queue(turn func()) {
	line.mutex.Lock()
	defer line.mutex.Unlock()
	line.turns = append(line.turns, turn)
	line.poke()
}

// line.mutex is held.
func (line *saves) queueSave(id int) {
	line.turns = append(line.turns, func() { line.run(id) })
	line.poke()
}

func (line *saves) nextTurn() func() {
	line.mutex.Lock()
	defer line.mutex.Unlock()
	if len(line.turns) == 0 {
		return nil
	}
	turn := line.turns[0]
	line.turns = slices.Delete(line.turns, 0, 1)
	return turn
}

func (line *saves) run(id int) {
	pending, found := line.begin(id)
	if !found {
		return
	}
	step, saveError := saveMoment(context.Background(), line.home, line.data, pending, func(percent int) { line.progress(pending.ID, percent) })
	failure := ""
	if saveError != nil {
		slog.Error("save failed", "path", pending.Path, "title", pending.Title, "step", step, "err", saveError)
		failure = step + " failed: " + lastLine(saveError)
	}
	line.finish(pending.ID, failure)
	if pending.Replaces != "" && failure == "" {
		line.replaced()
	}
}

// line.mutex is held.
func (line *saves) keep() {
	encoded, _ := json.Marshal(line.list)
	if writeError := writeWhole(line.file, encoded); writeError != nil {
		slog.Error("can't keep the Saves", "file", line.file, "err", writeError)
	}
}

type askedSave struct {
	Path  string  `json:"path"`
	Start float64 `json:"start"`
	End   float64 `json:"end"`
	Audio *int    `json:"audio"`
	Title string  `json:"title"`
}

var (
	errSaveEndsBeforeStart = errors.New("the Save ends before it starts")
	errNoVideo             = errors.New("The Trimmer can't play this Source: it has no video.")
	errNotAudioTrack       = errors.New("audio isn't one of the Source's audio tracks")
)

// Whatever stops a Source or a Moment opening answers as missing, so nothing outside Home is confirmed to exist.
type unopened struct{ error }

func (unopened) Is(target error) bool { return target == fs.ErrNotExist }

func planSave(callContext context.Context, home *os.Root, data string, asked askedSave) (save, error) {
	planned := save{Path: asked.Path, Start: asked.Start, End: asked.End, Audio: asked.Audio, Title: asked.Title}
	if planned.End < planned.Start {
		return save{}, errSaveEndsBeforeStart
	}
	opened, openError := sourceFile(home, data, planned.Path)
	if openError != nil {
		return save{}, unopened{openError}
	}
	defer opened.Close()
	probed, failure := readSource(callContext, opened)
	if failure != nil {
		return save{}, failure
	}
	if probed.video == nil {
		return save{}, errNoVideo
	}
	if planned.Audio != nil && (*planned.Audio < 0 || *planned.Audio >= len(probed.tracks)) {
		return save{}, errNotAudioTrack
	}
	return planned, nil
}

type namedSave struct {
	save
	SourceName string `json:"sourceName"`
}

func listedSaves(callContext context.Context, home *os.Root, data string, line *saves) []namedSave {
	listed := []namedSave{}
	var library []moment
	for _, each := range line.all() {
		if each.Replaces != "" && library == nil {
			var listError error
			if library, listError = listLibrary(callContext, home, data); listError != nil {
				slog.Error("can't name the Moments re-trims replace", "err", listError)
				library = []moment{}
			}
		}
		if replaced, found := replacedIn(library, each); found {
			each.Title = replaced.Title
		}
		listed = append(listed, namedSave{each, sourceName(home.FS(), each.Path)})
	}
	return listed
}

func (line *saves) add(planned save) save {
	line.mutex.Lock()
	defer line.mutex.Unlock()
	return line.appendSave(planned)
}

// line.mutex is held.
func (line *saves) appendSave(planned save) save {
	// The millisecond it's made, so an ID a page holds from before a restart is never another Save's.
	line.lastID = max(int(time.Now().UnixMilli()), line.lastID+1)
	planned.ID, planned.State, planned.Error = line.lastID, saveWaiting, ""
	line.list = append(line.list, planned)
	line.keep()
	line.queueSave(planned.ID)
	return planned
}

func (line *saves) poke() {
	select {
	case line.wake <- struct{}{}:
	default:
	}
}

var (
	errNoSave    = errors.New("no such Save")
	errNotFailed = errors.New("the Save hasn't failed")
)

func (line *saves) indexOf(id int) int {
	return slices.IndexFunc(line.list, func(listed save) bool { return listed.ID == id })
}

func (line *saves) findFailed(id int) (int, error) {
	index := line.indexOf(id)
	if index < 0 {
		return index, errNoSave
	}
	if line.list[index].State != saveFailed {
		return index, errNotFailed
	}
	return index, nil
}

func (line *saves) retry(id int) (save, error) {
	line.mutex.Lock()
	defer line.mutex.Unlock()
	index, findError := line.findFailed(id)
	if findError != nil {
		return save{}, findError
	}
	retried := line.list[index]
	retried.State, retried.Error = saveWaiting, ""
	line.list = append(slices.Delete(line.list, index, index+1), retried)
	line.keep()
	line.queueSave(retried.ID)
	return retried, nil
}

func (line *saves) dismiss(id int) error {
	line.mutex.Lock()
	defer line.mutex.Unlock()
	index, findError := line.findFailed(id)
	if findError == nil {
		line.list = slices.Delete(line.list, index, index+1)
		line.keep()
	}
	return findError
}

var errSourceNeeded = errors.New("a Save from this Source is waiting, saving or failed, and a retry needs the Source")

// act runs with line.mutex held.
func (line *saves) unless(holds func(save) bool, refusal error, act func() error) error {
	line.mutex.Lock()
	defer line.mutex.Unlock()
	if slices.ContainsFunc(line.list, holds) {
		return refusal
	}
	return act()
}

func (line *saves) all() []save {
	line.mutex.Lock()
	defer line.mutex.Unlock()
	return slices.Clone(line.list)
}

func (line *saves) retrimming() map[string]bool {
	line.mutex.Lock()
	defer line.mutex.Unlock()
	identities := map[string]bool{}
	for _, listed := range line.list {
		if listed.Replaces != "" && listed.State != saveFailed {
			identities[listed.Replaces] = true
		}
	}
	return identities
}

func (line *saves) begin(id int) (save, bool) {
	line.mutex.Lock()
	defer line.mutex.Unlock()
	index := line.indexOf(id)
	if index < 0 || line.list[index].State != saveWaiting {
		return save{}, false
	}
	line.list[index].State, line.list[index].Percent = saveSaving, 0
	line.keep()
	return line.list[index], true
}

func (line *saves) progress(id, percent int) {
	line.mutex.Lock()
	defer line.mutex.Unlock()
	if index := line.indexOf(id); index >= 0 {
		line.list[index].Percent = percent
	}
}

func (line *saves) finish(id int, failure string) {
	line.mutex.Lock()
	defer line.mutex.Unlock()
	defer line.keep()
	index := line.indexOf(id)
	if failure == "" {
		line.list = slices.Delete(line.list, index, index+1)
		return
	}
	line.list[index].State, line.list[index].Error = saveFailed, failure
}

// The dotfile is in the Moments folder itself: a rename across two mounts isn't atomic.
func saveMoment(callContext context.Context, home *os.Root, data string, planned save, progress func(percent int)) (step string, failure error) {
	defer func() {
		if panicked := recover(); panicked != nil {
			slog.Error("save panicked", "stack", string(debug.Stack()))
			step, failure = "Save", fmt.Errorf("%v", panicked)
		}
	}()
	var replaced moment
	cutFrom := planned.Path
	if planned.Replaces != "" {
		replaced, cutFrom, failure = checkRetrim(callContext, home, data, planned)
		if failure != nil {
			return "Open", failure
		}
	}
	opened, failure := sourceFile(home, data, cutFrom)
	if failure != nil {
		return "Open", failure
	}
	defer opened.Close()
	probed, failure := readSource(callContext, opened)
	if failure != nil {
		return "Read", failure
	}
	if planned.Audio != nil {
		if *planned.Audio < 0 || *planned.Audio >= len(probed.tracks) {
			return "Read", errors.New("the audio track chosen is gone")
		}
		probed.audio = &probed.tracks[*planned.Audio]
	} else if planned.Replaces != "" && cutFrom == replaced.SourcePath {
		probed.audio = nil
	}
	// FFmpeg makes the file, as any file in Home is made: a temporary file would be the owner's alone.
	dotfile := filepath.Join(home.Name(), "Moments", fmt.Sprintf(".saving-%d.mp4", planned.ID))
	defer os.Remove(dotfile)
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
	start, lastFrame, failure := cutMoment(callContext, opened, probed, origin, planned.Start, planned.End, dotfile, progress)
	if failure != nil {
		return "Write", failure
	}
	if failure := syncToDisk(dotfile); failure != nil {
		return "Write", failure
	}
	if failure := checkSave(callContext, dotfile, lastFrame-start, probed.video.frameLengthSeconds()); failure != nil {
		return "Check", failure
	}
	if planned.Replaces != "" {
		return "Move", replaceMoment(callContext, home, data, dotfile, planned)
	}
	_, failure = place(dotfile, cmp.Or(cleanTitle(planned.Title), cleanTitle(prefill(origin.SourceName, start))), ".mp4")
	return "Move", failure
}

var checkSave = checkMoment
