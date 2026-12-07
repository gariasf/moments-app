package main

import (
	"bytes"
	"encoding/json"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

func TestARetrimFromTheSourceReplacesTheMoment(t *testing.T) {
	home, _ := newHome(t)
	source := filepath.Join(home, "Videos/Tracks.mkv")
	clip(t, source, "-t", "12", "-c:v", "libx264", "-g", "48", "-keyint_min", "48", "-sc_threshold", "0",
		"-map", "0:v", "-map", "1:a", "-map", "1:a", "-c:a", "aac", "-metadata:s:a:0", "language=eng", "-metadata:s:a:1", "language=spa")
	server := serve(t, home)
	postSave(t, server, map[string]any{"path": "Videos/Tracks.mkv", "start": 4.5, "end": 6.5, "audio": 1, "title": "Older"})
	waitForSaves(t, server)
	postSave(t, server, map[string]any{"path": "Videos/Tracks.mkv", "start": 1, "end": 2, "title": "Newer"})
	waitForSaves(t, server)
	file := filepath.Join(home, "Moments/Older.mp4")
	before := formatTags(t, file)
	posters := filepath.Join(appData(home), "cache/posters")
	oldPoster := posterOf(t, server, "Older")

	opens := retrimOf(t, server, "Older")
	if want := (retrimOpening{"Videos/Tracks.mkv", 4, parsed(t, before["moments.end"])}); opens != want {
		t.Errorf("a re-trim of the Moment opens on %+v, want its Source at its stored marks, %+v", opens, want)
	}
	if status, why := postRetrim(t, server, "Older", map[string]any{"path": "Videos/Tracks.mkv", "start": 2.5, "end": 8.5}); status != http.StatusAccepted {
		t.Fatalf("POST the re-trim: %d %s, want %d", status, why, http.StatusAccepted)
	}
	waitForSaves(t, server)

	if got, want := names(t, filepath.Join(home, "Moments")), []string{"Newer.mp4", "Older.mp4", "Tears of Steel (2012).mp4"}; !slices.Equal(got, want) {
		t.Errorf("the Moments folder holds %q, want %q", got, want)
	}
	start, end := atOrBefore(keyframeTimes(t, source), 2.5), atOrBefore(cleanEnds(t, source), 8.5)
	frames := packetTimes(t, source, "V")
	after := formatTags(t, file)
	for key, want := range map[string]string{"creation_time": before["creation_time"], "moments.source_name": before["moments.source_name"],
		"moments.source_path": before["moments.source_path"], "moments.audio_track": "1"} {
		if after[key] != want {
			t.Errorf("the re-trimmed Moment's %s is %q, want %q", key, after[key], want)
		}
	}
	for key, want := range map[string]float64{"moments.start": start, "moments.end": frames[slices.Index(frames, end)+1]} {
		if got := parsed(t, after[key]); math.Abs(got-want) > 0.001 {
			t.Errorf("the re-trimmed Moment's %s is %v, want %v", key, got, want)
		}
	}
	if got := firstPacket(t, file); got != "0.000000,K__" {
		t.Errorf("the re-trimmed Moment's first video packet is %s, want a keyframe at 0", got)
	}
	if got := probed(t, file, "a:0", "stream_tags=language"); got != "spa" {
		t.Errorf("the re-trimmed Moment's audio is in %q, want the Moment's own track's spa", got)
	}
	var library []libraryMoment
	readJSON(t, []byte(get(t, server.URL+"/api/moments", "application/json")), &library)
	if len(library) != 3 || library[1].Title != "Older" || math.Abs(library[1].Length-(parsed(t, after["moments.end"])-start)) > 0.1 {
		t.Errorf("the Library lists %+v, want Older second, %v s long", library, parsed(t, after["moments.end"])-start)
	}
	if left := names(t, posters); len(left) != 0 {
		t.Errorf("the posters cached are %q, want the old poster removed", left)
	}
	if bytes.Equal(posterOf(t, server, "Older"), oldPoster) {
		t.Error("the re-trimmed Moment's poster is the old one, want its new first frame")
	}
}

func parsed(t *testing.T, seconds string) float64 {
	t.Helper()
	value, failure := strconv.ParseFloat(seconds, 64)
	if failure != nil {
		t.Fatal(failure)
	}
	return value
}

func TestTheSourceRuleSendsARetrimToTheMomentsOwnFile(t *testing.T) {
	everyTwoSeconds := []string{"-c:v", "libx264", "-g", "48", "-keyint_min", "48", "-sc_threshold", "0"}
	twoTracks := []string{"-map", "0:v", "-map", "1:a", "-map", "1:a", "-c:a", "aac"}
	for name, replacement := range map[string][]string{
		"shorter":               slices.Concat([]string{"-t", "5"}, everyTwoSeconds, twoTracks),
		"no keyframe at 4 s":    slices.Concat([]string{"-t", "12", "-c:v", "libx264", "-g", "30", "-keyint_min", "30", "-sc_threshold", "0"}, twoTracks),
		"the second track gone": slices.Concat([]string{"-t", "12"}, everyTwoSeconds, []string{"-c:a", "aac"}),
	} {
		t.Run(name, func(t *testing.T) {
			home, _ := newHome(t)
			source := filepath.Join(home, "Videos/Tracks.mkv")
			clip(t, source, slices.Concat([]string{"-t", "12"}, everyTwoSeconds, twoTracks)...)
			server := serve(t, home)
			postSave(t, server, map[string]any{"path": "Videos/Tracks.mkv", "start": 4.5, "end": 6.5, "audio": 1, "title": "Moment"})
			waitForSaves(t, server)
			if failure := os.Remove(source); failure != nil {
				t.Fatal(failure)
			}
			clip(t, source, replacement...)

			if got, want := retrimOf(t, server, "Moment"), (retrimOpening{"Moments/Moment.mp4", 0, listedLength(t, server, "Moment")}); got != want {
				t.Errorf("a re-trim opens on %+v, want the Moment's own file, %+v", got, want)
			}
			if status, why := postRetrim(t, server, "Moment", map[string]any{"path": "Videos/Tracks.mkv", "start": 2.5, "end": 8.5}); status != http.StatusConflict {
				t.Errorf("POST a re-trim from the Source: %d %s, want %d", status, why, http.StatusConflict)
			}
		})
	}
}

func TestARetrimFromTheMomentsOwnFileCopiesAShorterStretch(t *testing.T) {
	home, _ := newHome(t)
	source := filepath.Join(home, "Videos/Tracks.mkv")
	clip(t, source, "-t", "12", "-c:v", "libx264", "-g", "48", "-keyint_min", "48", "-sc_threshold", "0",
		"-map", "0:v", "-map", "1:a", "-map", "1:a", "-c:a", "aac", "-metadata:s:a:1", "language=spa")
	server := serve(t, home)
	postSave(t, server, map[string]any{"path": "Videos/Tracks.mkv", "start": 2.5, "end": 9.5, "audio": 1, "title": "Moment"})
	waitForSaves(t, server)
	if failure := os.Remove(source); failure != nil {
		t.Fatal(failure)
	}
	file := filepath.Join(home, "Moments/Moment.mp4")
	oldFile := filepath.Join(t.TempDir(), "old.mp4")
	if failure := os.WriteFile(oldFile, readFile(t, file), 0o644); failure != nil {
		t.Fatal(failure)
	}
	before := formatTags(t, oldFile)
	opens := retrimOf(t, server, "Moment")
	for _, endpoint := range []string{"/api/source", "/api/source/stream", "/api/source/thumbnail", "/api/source/frames"} {
		if got := status(t, server, endpoint, opens.Path); got != http.StatusOK {
			t.Errorf("%s for the Moment's own file %q: %d, want 200", endpoint, opens.Path, got)
		}
	}
	for _, outside := range []map[string]any{{"path": opens.Path, "start": -1, "end": 4}, {"path": opens.Path, "start": 0, "end": opens.End + 1}} {
		if status, why := postRetrim(t, server, "Moment", outside); status != http.StatusBadRequest {
			t.Errorf("POST a re-trim from the Moment's own file at %v–%v: %d %s, want %d", outside["start"], outside["end"], status, why, http.StatusBadRequest)
		}
	}

	if status, why := postRetrim(t, server, "Moment", map[string]any{"path": opens.Path, "start": 2.5, "end": 5.5}); status != http.StatusAccepted {
		t.Fatalf("POST the re-trim: %d %s", status, why)
	}
	waitForSaves(t, server)

	for _, streamSpecifier := range []string{"V", "a"} {
		if !run(packetHashes(t, file, streamSpecifier), packetHashes(t, oldFile, streamSpecifier)) {
			t.Errorf("the re-trimmed Moment's %s packets aren't a run of the old Moment's, want them copied", streamSpecifier)
		}
	}
	if got := firstPacket(t, file); got != "0.000000,K__" {
		t.Errorf("the re-trimmed Moment's first video packet is %s, want a keyframe at 0", got)
	}
	oldStart := parsed(t, before["moments.start"])
	start, end := atOrBefore(keyframeTimes(t, oldFile), 2.5), atOrBefore(cleanEnds(t, oldFile), 5.5)
	frames := packetTimes(t, oldFile, "V")
	after := formatTags(t, file)
	for key, want := range map[string]float64{"moments.start": oldStart + start, "moments.end": oldStart + frames[slices.Index(frames, end)+1]} {
		if got := parsed(t, after[key]); math.Abs(got-want) > 0.001 {
			t.Errorf("the re-trimmed Moment's %s is %v, want %v", key, got, want)
		}
	}
	for _, key := range []string{"creation_time", "moments.source_name", "moments.source_path", "moments.audio_track"} {
		if after[key] != before[key] {
			t.Errorf("the re-trimmed Moment's %s is %q, want %q, as it was", key, after[key], before[key])
		}
	}
	if got := probed(t, file, "a:0", "stream_tags=language"); got != "spa" {
		t.Errorf("the re-trimmed Moment's audio is in %q, want its own track's spa", got)
	}
}

func TestARetrimFromAMomentWithOneKeyframeMovesItsEndAndFollowsARename(t *testing.T) {
	home, _ := newHome(t)
	slowSource(t, home)
	source := filepath.Join(home, "Videos/Clip.mkv")
	clip(t, source, "-t", "8", "-c:v", "libx264", "-g", "1000", "-c:a", "aac")
	server := serve(t, home)
	postSave(t, server, map[string]any{"path": "Videos/Clip.mkv", "start": 0, "end": 4, "title": "Clip"})
	waitForSaves(t, server)
	if failure := os.Remove(source); failure != nil {
		t.Fatal(failure)
	}
	if got := len(keyframeTimes(t, filepath.Join(home, "Moments/Clip.mp4"))); got != 1 {
		t.Fatalf("the Moment has %d keyframes, want 1", got)
	}
	opens := retrimOf(t, server, "Clip")

	postSave(t, server, map[string]any{"path": "Videos/Slow.mkv", "start": 0, "end": 59, "title": "Slow"})
	if status, why := postRetrim(t, server, "Clip", map[string]any{"path": opens.Path, "start": 0, "end": 2}); status != http.StatusAccepted {
		t.Fatalf("POST the re-trim: %d %s", status, why)
	}
	if status, title := rename(t, server, "Clip", "Renamed"); status != http.StatusOK || title != "Renamed" {
		t.Fatalf("renaming the Moment while its re-trim waits: %d %q", status, title)
	}
	waitForSaves(t, server)

	if got := listedLength(t, server, "Renamed"); math.Abs(got-2) > 0.1 {
		t.Errorf("the re-trimmed Moment is %v s long, want about 2", got)
	}
}

func TestARetrimThatMovesOnlyTheStartKeepsTheEnd(t *testing.T) {
	home, _ := newHome(t)
	clip(t, filepath.Join(home, "Videos/Clip.mkv"), "-t", "8", "-c:v", "libx264", "-bf", "0", "-g", "48", "-keyint_min", "48", "-sc_threshold", "0", "-c:a", "aac")
	server := serve(t, home)
	postSave(t, server, map[string]any{"path": "Videos/Clip.mkv", "start": 2.5, "end": 4.5, "title": "Clip"})
	waitForSaves(t, server)
	file := filepath.Join(home, "Moments/Clip.mp4")
	before := formatTags(t, file)["moments.end"]
	opens := retrimOf(t, server, "Clip")

	if status, why := postRetrim(t, server, "Clip", map[string]any{"path": opens.Path, "start": 0.5, "end": opens.End}); status != http.StatusAccepted {
		t.Fatalf("POST the re-trim: %d %s", status, why)
	}
	waitForSaves(t, server)

	if got := formatTags(t, file)["moments.end"]; got != before {
		t.Errorf("the Moment's end is %s after moving only its start, want %s, as it was", got, before)
	}
}

func TestARetrimThatChangesNothingEndsBeforeItStartsOrHasNoIdentityIsRefused(t *testing.T) {
	home, _ := newHome(t)
	clip(t, filepath.Join(home, "Videos/Clip.mkv"), "-t", "8", "-c:v", "libx264", "-g", "48", "-c:a", "aac")
	server := serve(t, home)
	postSave(t, server, map[string]any{"path": "Videos/Clip.mkv", "start": 2.5, "end": 4.5, "title": "Clip"})
	waitForSaves(t, server)
	clip(t, filepath.Join(home, "Moments/Untagged.mp4"), "-t", "4", "-c:v", "libx264", "-c:a", "aac")
	opens := retrimOf(t, server, "Clip")

	unmoved := map[string]any{"path": opens.Path, "start": opens.Start, "end": opens.End}
	if status, why := postRetrim(t, server, "Clip", unmoved); status != http.StatusBadRequest {
		t.Errorf("POST a re-trim whose marks didn't move: %d %s, want %d", status, why, http.StatusBadRequest)
	}
	swapped := map[string]any{"path": opens.Path, "start": opens.End, "end": opens.Start}
	if got, why := postRetrim(t, server, "Clip", swapped); got != http.StatusBadRequest {
		t.Errorf("POST a re-trim that ends before it starts: %d %s, want %d", got, why, http.StatusBadRequest)
	}
	if got, _ := ask(t, server, http.MethodGet, "/api/moments/Untagged/retrim", ""); got != http.StatusConflict {
		t.Errorf("GET a re-trim of a file without moments.* tags: %d, want %d", got, http.StatusConflict)
	}
	if status, why := postRetrim(t, server, "Untagged", map[string]any{"path": "Moments/Untagged.mp4", "start": 0, "end": 2}); status != http.StatusConflict {
		t.Errorf("POST a re-trim of a file without moments.* tags: %d %s, want %d", status, why, http.StatusConflict)
	}
	if got := listSaves(t, server); len(got) != 0 {
		t.Errorf("the server lists %+v, want no Saves", got)
	}
}

func TestARetrimOfAMissingMomentIsNotFoundUnlessItsBodyIsntJSON(t *testing.T) {
	server := serve(t, emptyLibrary(t))

	if got, _ := ask(t, server, http.MethodGet, "/api/moments/Missing/retrim", ""); got != http.StatusNotFound {
		t.Errorf("GET a re-trim of a missing Moment: %d, want %d", got, http.StatusNotFound)
	}
	if got, why := postRetrim(t, server, "Missing", map[string]any{"path": "Moments/Missing.mp4", "start": 0, "end": 1}); got != http.StatusNotFound {
		t.Errorf("POST a re-trim of a missing Moment: %d %s, want %d", got, why, http.StatusNotFound)
	}
	for _, body := range []string{``, `not JSON`} {
		if got, _ := ask(t, server, http.MethodPost, "/api/moments/Missing/retrim", body); got != http.StatusBadRequest {
			t.Errorf("POST a re-trim of a missing Moment with the body %q: %d, want %d", body, got, http.StatusBadRequest)
		}
	}
}

func TestARetrimThatFailsLeavesTheMomentAsItWasUntilRetried(t *testing.T) {
	home, _ := newHome(t)
	clip(t, filepath.Join(home, "Videos/Clip.mkv"), "-t", "8", "-c:v", "libx264", "-g", "48", "-keyint_min", "48", "-sc_threshold", "0", "-c:a", "aac")
	fail := failChecks(t)
	server := serve(t, home)
	postSave(t, server, map[string]any{"path": "Videos/Clip.mkv", "start": 2.5, "end": 4.5, "title": "Clip"})
	waitForSaves(t, server)
	moments, file := filepath.Join(home, "Moments"), filepath.Join(home, "Moments/Clip.mp4")
	before, old := names(t, moments), readFile(t, file)
	fail.Store(true)

	if status, why := postRetrim(t, server, "Clip", map[string]any{"path": "Videos/Clip.mkv", "start": 0.5, "end": 6.5}); status != http.StatusAccepted {
		t.Fatalf("POST the re-trim: %d %s", status, why)
	}
	failed := waitForFailure(t, server, "Clip")

	if !bytes.Equal(readFile(t, file), old) {
		t.Error("after the failed re-trim, the Moment's file has changed, want it byte for byte")
	}
	if got := names(t, moments); !slices.Equal(got, before) {
		t.Errorf("after the failed re-trim, the Moments folder holds %q, want only what it held, %q", got, before)
	}
	fail.Store(false)
	if code, _ := askSave(t, server, http.MethodPost, failed.ID, "/retry"); code != http.StatusOK {
		t.Fatalf("POST retry of the failed re-trim: %d", code)
	}
	waitForSaves(t, server)
	if got := formatTags(t, file)["moments.start"]; got != "0" {
		t.Errorf("the retried re-trim's start is %q, want 0", got)
	}
}

func TestAPendingRetrimHoldsItsMomentUntilDismissed(t *testing.T) {
	home, _ := newHome(t)
	clip(t, filepath.Join(home, "Videos/Clip.mkv"), "-t", "8", "-c:v", "libx264", "-g", "48", "-keyint_min", "48", "-sc_threshold", "0", "-c:a", "aac")
	fail := failChecks(t)
	server := serve(t, home)
	postSave(t, server, map[string]any{"path": "Videos/Clip.mkv", "start": 2.5, "end": 4.5, "title": "Clip"})
	waitForSaves(t, server)
	fail.Store(true)
	retrim := map[string]any{"path": "Videos/Clip.mkv", "start": 0.5, "end": 6.5}
	if status, why := postRetrim(t, server, "Clip", retrim); status != http.StatusAccepted {
		t.Fatalf("POST the re-trim: %d %s", status, why)
	}
	failed := waitForFailure(t, server, "Clip")

	if status, _ := askDelete(t, server, "Clip"); status != http.StatusConflict {
		t.Errorf("deleting the Moment while its re-trim has failed answers %d, want %d", status, http.StatusConflict)
	}
	if status, why := postRetrim(t, server, "Clip", retrim); status != http.StatusConflict || !strings.Contains(why, "on its way") {
		t.Errorf("POST a second re-trim: %d %s, want %d saying one is on its way", status, why, http.StatusConflict)
	}
	if got := len(listSaves(t, server)); got != 1 {
		t.Errorf("the server lists %d Saves, want the one re-trim", got)
	}
	if code, _ := askSave(t, server, http.MethodDelete, failed.ID, ""); code != http.StatusNoContent {
		t.Fatalf("DELETE the failed re-trim: %d", code)
	}
	fail.Store(false)
	if status, why := postRetrim(t, server, "Clip", retrim); status != http.StatusAccepted {
		t.Errorf("POST a re-trim after the first was dismissed: %d %s, want %d", status, why, http.StatusAccepted)
	}
	waitForSaves(t, server)
	if status, _ := askDelete(t, server, "Clip"); status != http.StatusNoContent {
		t.Errorf("deleting the Moment after its re-trim answers %d, want %d", status, http.StatusNoContent)
	}
}

func TestARetrimWhoseMomentIsGoneFailsAndWritesNothing(t *testing.T) {
	home, _ := newHome(t)
	slowSource(t, home)
	clip(t, filepath.Join(home, "Videos/Clip.mkv"), "-t", "8", "-c:v", "libx264", "-g", "48", "-keyint_min", "48", "-sc_threshold", "0", "-c:a", "aac")
	server := serve(t, home)
	postSave(t, server, map[string]any{"path": "Videos/Clip.mkv", "start": 2.5, "end": 4.5, "title": "Clip"})
	waitForSaves(t, server)
	postSave(t, server, map[string]any{"path": "Videos/Slow.mkv", "start": 0, "end": 59, "title": "Slow"})
	if status, why := postRetrim(t, server, "Clip", map[string]any{"path": "Videos/Clip.mkv", "start": 0.5, "end": 6.5}); status != http.StatusAccepted {
		t.Fatalf("POST the re-trim: %d %s", status, why)
	}
	if failure := os.Remove(filepath.Join(home, "Moments/Clip.mp4")); failure != nil {
		t.Fatal(failure)
	}

	if failed := waitForFailure(t, server, "Clip"); !strings.Contains(failed.Error, "gone") {
		t.Errorf("the re-trim failed with %q, want it to say the Moment is gone", failed.Error)
	}
	if got, want := names(t, filepath.Join(home, "Moments")), []string{"Slow.mp4", "Tears of Steel (2012).mp4"}; !slices.Equal(got, want) {
		t.Errorf("the Moments folder holds %q, want %q", got, want)
	}
}

func TestOfTwoFilesWithTheSameInstantARetrimReplacesTheOneItWasStartedOn(t *testing.T) {
	home, _ := newHome(t)
	slowSource(t, home)
	clip(t, filepath.Join(home, "Videos/Clip.mkv"), "-t", "8", "-c:v", "libx264", "-g", "48", "-keyint_min", "48", "-sc_threshold", "0", "-c:a", "aac")
	server := serve(t, home)
	postSave(t, server, map[string]any{"path": "Videos/Clip.mkv", "start": 2.5, "end": 4.5, "title": "Clip"})
	waitForSaves(t, server)
	original := readFile(t, filepath.Join(home, "Moments/Clip.mp4"))
	if failure := os.WriteFile(filepath.Join(home, "Moments/Copy.mp4"), original, 0o644); failure != nil {
		t.Fatal(failure)
	}
	postSave(t, server, map[string]any{"path": "Videos/Slow.mkv", "start": 0, "end": 59, "title": "Slow"})
	if status, why := postRetrim(t, server, "Copy", map[string]any{"path": "Videos/Clip.mkv", "start": 0.5, "end": 6.5}); status != http.StatusAccepted {
		t.Fatalf("POST the re-trim: %d %s", status, why)
	}
	if status, title := rename(t, server, "Copy", "Zed"); status != http.StatusOK || title != "Zed" {
		t.Fatalf("renaming the copy while its re-trim waits: %d %q", status, title)
	}
	waitForSaves(t, server)

	if !bytes.Equal(readFile(t, filepath.Join(home, "Moments/Clip.mp4")), original) {
		t.Error("the file the re-trim wasn't started on has changed, want it byte for byte")
	}
	if got := formatTags(t, filepath.Join(home, "Moments/Zed.mp4"))["moments.start"]; got != "0" {
		t.Errorf("the re-trimmed copy's start is %q, want the re-trim's, 0", got)
	}
}

func TestOfTwoFilesWithOneTitleARetrimReplacesTheOneItWasStartedOn(t *testing.T) {
	home, _ := newHome(t)
	clip(t, filepath.Join(home, "Videos/Clip.mkv"), "-t", "8", "-c:v", "libx264", "-g", "48", "-keyint_min", "48", "-sc_threshold", "0", "-c:a", "aac")
	server := serve(t, home)
	older, newer := filepath.Join(home, "Moments/Clip.MP4"), filepath.Join(home, "Moments/Clip.mp4")
	postSave(t, server, map[string]any{"path": "Videos/Clip.mkv", "start": 2.5, "end": 4.5, "title": "Clip"})
	waitForSaves(t, server)
	if failure := os.Rename(newer, older); failure != nil {
		t.Fatal(failure)
	}
	postSave(t, server, map[string]any{"path": "Videos/Clip.mkv", "start": 4.5, "end": 6.5, "title": "Clip"})
	waitForSaves(t, server)
	if failure := os.Rename(filepath.Join(home, "Moments/Clip (2).mp4"), newer); failure != nil {
		t.Fatal(failure)
	}
	original := readFile(t, older)

	if status, why := postRetrim(t, server, "Clip", map[string]any{"path": "Videos/Clip.mkv", "start": 0.5, "end": 6.5}); status != http.StatusAccepted {
		t.Fatalf("POST the re-trim: %d %s", status, why)
	}
	waitForSaves(t, server)

	if !bytes.Equal(readFile(t, older), original) {
		t.Error("Clip.MP4, listed after the newer Clip.mp4, has changed, want it byte for byte")
	}
	if got := formatTags(t, newer)["moments.start"]; got != "0" {
		t.Errorf("Clip.mp4, the one the re-trim started on, starts at %q, want the re-trim's, 0", got)
	}
}

func TestARetrimWhoseMomentIsGoneLeavesAFileWithTheSameInstantAlone(t *testing.T) {
	home, _ := newHome(t)
	slowSource(t, home)
	clip(t, filepath.Join(home, "Videos/Clip.mkv"), "-t", "8", "-c:v", "libx264", "-g", "48", "-keyint_min", "48", "-sc_threshold", "0", "-c:a", "aac")
	server := serve(t, home)
	postSave(t, server, map[string]any{"path": "Videos/Clip.mkv", "start": 2.5, "end": 4.5, "title": "Clip"})
	waitForSaves(t, server)
	original := readFile(t, filepath.Join(home, "Moments/Clip.mp4"))
	if failure := os.WriteFile(filepath.Join(home, "Moments/Copy.mp4"), original, 0o644); failure != nil {
		t.Fatal(failure)
	}
	postSave(t, server, map[string]any{"path": "Videos/Slow.mkv", "start": 0, "end": 59, "title": "Slow"})
	if status, why := postRetrim(t, server, "Copy", map[string]any{"path": "Videos/Clip.mkv", "start": 0.5, "end": 6.5}); status != http.StatusAccepted {
		t.Fatalf("POST the re-trim: %d %s", status, why)
	}
	if failure := os.Remove(filepath.Join(home, "Moments/Copy.mp4")); failure != nil {
		t.Fatal(failure)
	}

	if failed := waitForFailure(t, server, "Copy"); !strings.Contains(failed.Error, "gone") {
		t.Errorf("the re-trim failed with %q, want it to say the Moment is gone", failed.Error)
	}
	if !bytes.Equal(readFile(t, filepath.Join(home, "Moments/Clip.mp4")), original) {
		t.Error("the file with the same instant has changed, want it byte for byte")
	}
}

func TestTheSavesListNamesTheMomentARetrimReplacesByItsCurrentTitle(t *testing.T) {
	home, _ := newHome(t)
	slowSource(t, home)
	clip(t, filepath.Join(home, "Videos/Clip.mkv"), "-t", "8", "-c:v", "libx264", "-g", "48", "-keyint_min", "48", "-sc_threshold", "0", "-c:a", "aac")
	server := serve(t, home)
	postSave(t, server, map[string]any{"path": "Videos/Clip.mkv", "start": 2.5, "end": 4.5, "title": "Clip"})
	waitForSaves(t, server)
	var library []libraryMoment
	readJSON(t, []byte(get(t, server.URL+"/api/moments", "application/json")), &library)
	identity := library[slices.IndexFunc(library, func(listed libraryMoment) bool { return listed.Title == "Clip" })].Identity
	postSave(t, server, map[string]any{"path": "Videos/Slow.mkv", "start": 0, "end": 59, "title": "Slow"})
	if status, why := postRetrim(t, server, "Clip", map[string]any{"path": "Videos/Clip.mkv", "start": 0.5, "end": 6.5}); status != http.StatusAccepted {
		t.Fatalf("POST the re-trim: %d %s", status, why)
	}
	if failure := os.Rename(filepath.Join(home, "Moments/Clip.mp4"), filepath.Join(home, "Moments/Moved.mp4")); failure != nil {
		t.Fatal(failure)
	}

	saves := listSaves(t, server)
	if len(saves) != 2 || saves[0].Title != "Slow" || saves[0].Replaces != "" || saves[1].Title != "Moved" || saves[1].Replaces != identity {
		t.Errorf("the server lists %+v, want Slow as a new Moment, then a re-trim replacing %s titled Moved", saves, identity)
	}
	if status, _ := askDelete(t, server, "Moved"); status != http.StatusConflict {
		t.Errorf("deleting the Moment renamed in Files while its re-trim waits answers %d, want %d", status, http.StatusConflict)
	}
	waitForSaves(t, server)
}

func TestTheOldMomentPlaysUntilItsRetrimIsWhole(t *testing.T) {
	home, _ := newHome(t)
	slowSource(t, home)
	server := serve(t, home)
	postSave(t, server, map[string]any{"path": "Videos/Slow.mkv", "start": 0, "end": 3, "title": "Slow"})
	waitForSaves(t, server)
	old := readFile(t, filepath.Join(home, "Moments/Slow.mp4"))

	if status, why := postRetrim(t, server, "Slow", map[string]any{"path": "Videos/Slow.mkv", "start": 0, "end": 59}); status != http.StatusAccepted {
		t.Fatalf("POST the re-trim: %d %s", status, why)
	}
	answeredWhileSaving := false
	eventually(t, "the re-trim to be done", func() ([]listedSave, bool) {
		played := get(t, server.URL+"/api/moments/Slow/file", "video/mp4")
		current := listSaves(t, server)
		if failed := slices.IndexFunc(current, func(listed listedSave) bool { return listed.State == "failed" }); failed >= 0 {
			t.Fatalf("the Save %q failed: %s", current[failed].Title, current[failed].Error)
		}
		if len(current) > 0 && current[0].State == "saving" && current[0].Percent > 0 {
			answeredWhileSaving = true
			if played != string(old) {
				t.Fatal("while the re-trim saves, the Moment plays another file, want the old one")
			}
		}
		return current, len(current) == 0
	})
	if !answeredWhileSaving {
		t.Error("the re-trim was never seen saving")
	}
	if got := listedLength(t, server, "Slow"); got < 58 {
		t.Errorf("the re-trimmed Moment is %v s long, want about 59", got)
	}
}

func TestARetrimFollowsARenameAndSurvivesARestart(t *testing.T) {
	home, _ := newHome(t)
	slowSource(t, home)
	clip(t, filepath.Join(home, "Videos/Clip.mkv"), "-t", "8", "-c:v", "libx264", "-g", "48", "-keyint_min", "48", "-sc_threshold", "0", "-c:a", "aac")
	listener, failure := net.Listen("tcp", "127.0.0.1:0")
	if failure != nil {
		t.Fatal(failure)
	}
	address := listener.Addr().String()
	listener.Close()
	server := &httptest.Server{URL: "http://" + address}
	process := startServer(t, home, address)
	postSave(t, server, map[string]any{"path": "Videos/Clip.mkv", "start": 2.5, "end": 4.5, "title": "Clip"})
	waitForSaves(t, server)

	postSave(t, server, map[string]any{"path": "Videos/Slow.mkv", "start": 0, "end": 59, "title": "Slow"})
	if status, why := postRetrim(t, server, "Clip", map[string]any{"path": "Videos/Clip.mkv", "start": 0.5, "end": 6.5}); status != http.StatusAccepted {
		t.Fatalf("POST the re-trim: %d %s", status, why)
	}
	stopServer(t, process, syscall.SIGKILL)
	startServer(t, home, address)
	if status, title := rename(t, server, "Clip", "Renamed"); status != http.StatusOK || title != "Renamed" {
		t.Fatalf("renaming the Moment while its re-trim waits: %d %q", status, title)
	}
	waitForSaves(t, server)

	if got, want := names(t, filepath.Join(home, "Moments")), []string{"Renamed.mp4", "Slow.mp4", "Tears of Steel (2012).mp4"}; !slices.Equal(got, want) {
		t.Errorf("the Moments folder holds %q, want %q", got, want)
	}
	if got := formatTags(t, filepath.Join(home, "Moments/Renamed.mp4"))["moments.start"]; got != "0" {
		t.Errorf("the renamed Moment's start is %q, want the re-trim's, 0", got)
	}
}

func listedLength(t *testing.T, server *httptest.Server, title string) float64 {
	t.Helper()
	var library []libraryMoment
	readJSON(t, []byte(get(t, server.URL+"/api/moments", "application/json")), &library)
	index := slices.IndexFunc(library, func(listed libraryMoment) bool { return listed.Title == title })
	if index < 0 {
		t.Fatalf("the Library doesn't list %q: %+v", title, library)
	}
	return library[index].Length
}

type retrimOpening struct {
	Path  string  `json:"path"`
	Start float64 `json:"start"`
	End   float64 `json:"end"`
}

func retrimOf(t *testing.T, server *httptest.Server, title string) (opens retrimOpening) {
	t.Helper()
	readJSON(t, []byte(get(t, server.URL+"/api/moments/"+url.PathEscape(title)+"/retrim", "application/json")), &opens)
	return opens
}

func postRetrim(t *testing.T, server *httptest.Server, title string, retrim map[string]any) (int, string) {
	t.Helper()
	body, failure := json.Marshal(retrim)
	if failure != nil {
		t.Fatal(failure)
	}
	return ask(t, server, http.MethodPost, "/api/moments/"+url.PathEscape(title)+"/retrim", string(body))
}
