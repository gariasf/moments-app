package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
)

type opening struct {
	Path  string  `json:"path"`
	Start float64 `json:"start"`
	End   float64 `json:"end"`
}

const (
	markToleranceSeconds     = 0.001
	keyframeToleranceSeconds = 1e-6
)

var (
	errNotSaved        = errors.New("not saved by Moments, so it can't be re-trimmed")
	errNotMoved        = errors.New("the re-trim's marks didn't move")
	errEndsBeforeStart = errors.New("the re-trim ends before it starts")
	errOpensElsewhere  = errors.New("a re-trim of this Moment opens on another file")
	errOutsideMoment   = errors.New("a re-trim from the Moment's own file can't start before 0 or end past its length")
	errMomentGone      = errors.New("the Moment re-trimmed is gone")
	errRetrimOnItsWay  = errors.New("a re-trim of this Moment is on its way")
	errHeldByRetrim    = errors.New("the Moment can be deleted after its re-trim")
)

func replacedIn(library []moment, planned save) (moment, bool) {
	index := slices.IndexFunc(library, func(listed moment) bool {
		return planned.Replaces != "" && listed.Identity == planned.Replaces && listed.inode == planned.Inode
	})
	if index < 0 {
		return moment{}, false
	}
	return library[index], true
}

func holdsMoment(library []moment, title string) func(save) bool {
	return func(listed save) bool {
		replaced, found := replacedIn(library, listed)
		return found && replaced.Title == title
	}
}

func replacedMoment(callContext context.Context, home *os.Root, data string, planned save) (moment, string, error) {
	library, listError := listLibrary(callContext, home, data)
	if listError != nil {
		return moment{}, "", listError
	}
	listed, found := replacedIn(library, planned)
	if !found {
		return moment{}, "", errMomentGone
	}
	path := filepath.Join("Moments", listed.file)
	if _, statError := home.Stat(path); errors.Is(statError, fs.ErrNotExist) {
		return moment{}, "", errMomentGone
	}
	return listed, path, nil
}

func opensOn(callContext context.Context, home *os.Root, data string, listed moment, path string) opening {
	if sourceStillThere(callContext, home, data, listed) {
		return opening{listed.SourcePath, listed.Start, listed.End}
	}
	return opening{path, 0, listed.LengthSeconds}
}

func sourceStillThere(callContext context.Context, home *os.Root, data string, listed moment) bool {
	opened, openError := sourceFile(home, data, listed.SourcePath)
	if openError != nil {
		return false
	}
	defer opened.Close()
	probed, readError := readSource(callContext, opened)
	if readError != nil || probed.durationSeconds < listed.End-markToleranceSeconds || listed.AudioTrack != nil && (*listed.AudioTrack < 0 || *listed.AudioTrack >= len(probed.tracks)) {
		return false
	}
	found, framesError := framesAround(callContext, opened, listed.Start, listed.Start)
	return framesError == nil && math.Abs(found.Keyframes[0]-listed.Start) < keyframeToleranceSeconds
}

func planRetrim(callContext context.Context, home *os.Root, data string, library []moment, title string, marks opening) (save, error) {
	listed, path, findError := titledIn(library, title)
	switch {
	case findError != nil:
		return save{}, findError
	case listed.Identity == "":
		return save{}, errNotSaved
	case marks.End < marks.Start:
		return save{}, errEndsBeforeStart
	}
	opens := opensOn(callContext, home, data, listed, path)
	startMoved, endMoved := math.Abs(marks.Start-opens.Start) >= markToleranceSeconds, math.Abs(marks.End-opens.End) >= markToleranceSeconds
	fromSource := opens.Path == listed.SourcePath
	switch {
	case marks.Path != opens.Path:
		return save{}, fmt.Errorf("%w: %s", errOpensElsewhere, opens.Path)
	case !startMoved && !endMoved:
		return save{}, errNotMoved
	case !fromSource && (marks.Start < 0 || marks.End > opens.End+markToleranceSeconds):
		return save{}, errOutsideMoment
	}
	end := marks.End
	if !endMoved {
		// A stored end is where the last frame stops showing; a Save cuts through the frame shown at its end.
		end -= markToleranceSeconds
	}
	planned := save{Path: marks.Path, Start: marks.Start, End: end, Title: title, Replaces: listed.Identity, Inode: listed.inode}
	if fromSource {
		planned.Audio = listed.AudioTrack
	}
	return planned, nil
}

func queueRetrim(callContext context.Context, home *os.Root, data string, line *saves, title string, marks opening) (save, error) {
	library, listError := listLibrary(callContext, home, data)
	if listError != nil {
		return save{}, listError
	}
	planned, planError := planRetrim(callContext, home, data, library, title, marks)
	if planError != nil {
		return save{}, planError
	}
	var added save
	if heldError := line.unless(holdsMoment(library, planned.Title), errRetrimOnItsWay, func() error {
		added = line.appendSave(planned)
		return nil
	}); heldError != nil {
		return save{}, heldError
	}
	return added, nil
}

func checkRetrim(callContext context.Context, home *os.Root, data string, planned save) (replaced moment, cutFrom string, failure error) {
	listed, path, findError := replacedMoment(callContext, home, data, planned)
	if findError != nil {
		return moment{}, "", findError
	}
	opens := opensOn(callContext, home, data, listed, path)
	if (opens.Path == listed.SourcePath) != (planned.Path == listed.SourcePath) {
		return moment{}, "", fmt.Errorf("the re-trim opens on %s now", opens.Path)
	}
	return listed, opens.Path, nil
}

func replaceMoment(callContext context.Context, home *os.Root, data, file string, planned save) error {
	// Held so a rename can't move the Moment between finding it and replacing it.
	placing.Lock()
	defer placing.Unlock()
	_, path, findError := replacedMoment(callContext, home, data, planned)
	if findError != nil {
		return findError
	}
	old, statError := home.Stat(path)
	if statError != nil {
		return statError
	}
	if renameError := os.Rename(file, filepath.Join(home.Name(), path)); renameError != nil {
		return renameError
	}
	syncFolderOf(filepath.Join(home.Name(), path))
	os.Remove(filepath.Join(data, "cache", posterName(old)))
	return nil
}
