package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestSaveCutsTheMarkedMoment(t *testing.T) {
	home, _ := newHome(t)
	subtitles := filepath.Join(t.TempDir(), "subtitles.srt")
	if err := os.WriteFile(subtitles, []byte("1\n00:00:01,000 --> 00:00:03,000\nHello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	every10s := []string{"-t", "25", "-g", "240", "-keyint_min", "240", "-sc_threshold", "0"}
	h264 := slices.Concat(every10s, []string{"-c:v", "libx264", "-bf", "3"})
	sources := map[string]struct {
		args       []string
		start, end float64
		audio      any
		carries    string
		copies     bool
	}{
		"Downloads/Movies/Late (2024)/Late.mkv": {slices.Concat(h264, []string{"-c:a", "aac", "-output_ts_offset", "10"}), 23.7, 31.3, nil, "avc1 8, mp4a mono", true},
		"Downloads/Movies/Clip (2024)/Clip.mp4": {slices.Concat(h264, []string{"-c:a", "aac"}), 13.7, 21.3, nil, "avc1 8, mp4a mono", true},
		"Videos/Open GOP.mkv": {[]string{"-t", "8", "-c:v", "libx265", "-x265-params", "log-level=error:keyint=48:min-keyint=48:scenecut=0:open-gop=1",
			"-c:a", "aac"}, 4.5, 7.3, nil, "hvc1, mp4a mono", true},
		"Downloads/metube/AV1 [aqz-KE-bpKQ].webm": {[]string{"-t", "8", "-c:v", "libsvtav1", "-preset", "12", "-g", "48", "-c:a", "libopus"}, 2.5, 6.3, nil, "av01, Opus mono", true},
		"Videos/Tracks.mkv": {slices.Concat([]string{"-i", subtitles}, h264, []string{"-map", "0:v", "-map", "1:a", "-map", "1:a", "-map", "2:s",
			"-c:a:0", "aac", "-c:a:1", "ac3", "-ch_layout:a:1", "5.1(side)", "-c:s", "srt"}), 13.7, 21.3, 1, "avc1 8, mp4a 5.1", false},
		"Videos/Silent.mp4": {slices.Concat(h264, []string{"-an", "-timecode", "01:00:00:00"}), 13.7, 21.3, nil, "avc1 8", false},
	}
	for name, s := range sources {
		clip(t, filepath.Join(home, name), s.args...)
	}
	srv := serve(t, home)

	for name, s := range sources {
		postSave(t, srv, map[string]any{"path": name, "start": s.start, "end": s.end, "audio": s.audio, "title": filepath.Base(name)})
	}
	waitForSaves(t, srv)

	for name, want := range sources {
		src, moment := filepath.Join(home, name), filepath.Join(home, "Moments", filepath.Base(name)+".mp4")
		start, end := atOrBefore(keyframeTimes(t, src), want.start), atOrBefore(cleanEnds(t, src), want.end)
		if got := firstPacket(t, moment); got != "0.000000,K__" {
			t.Errorf("%s: the Moment's first video packet is %s, want a keyframe at 0: 0.000000,K__", name, got)
		}
		var wantShown []float64
		for _, pts := range between(packetTimes(t, src, "V"), start, end) {
			wantShown = append(wantShown, pts-start)
		}
		if got := shownTimes(t, moment); !slices.EqualFunc(got, wantShown, func(a, b float64) bool { return math.Abs(a-b) <= 0.001 }) {
			t.Errorf("%s from %v s through %v s: the Moment shows %s, want %s", name, start, end, brief(got), brief(wantShown))
		}
		if got := carried(t, moment); got != want.carries {
			t.Errorf("%s: the Moment carries %s, want %s", name, got, want.carries)
		}
		if !run(packetHashes(t, moment, "V"), packetHashes(t, src, "V")) {
			t.Errorf("%s: the Moment's video packets aren't the Source's own", name)
		}
		if want.copies {
			hashes, copied := packetHashes(t, src, fmt.Sprint("a:", chosen(want.audio))), packetHashes(t, moment, "a")
			if !run(copied, hashes) {
				t.Errorf("%s: the Moment's audio packets aren't the Source's own", name)
			} else if got, want := decodedTimes(t, moment, "a")[0], decodedTimes(t, src, "a")[slices.Index(hashes, copied[0])]-start; math.Abs(got-want) > 0.001 {
				t.Errorf("%s: the Moment's first audio packet is at %v s, want %v s, as in the Source from the start", name, got, want)
			}
		}
		if boxes := boxTypes(readFile(t, moment)); slices.Index(boxes, "moov") > slices.Index(boxes, "mdat") {
			t.Errorf("%s: the Moment's boxes are %s, want its index, the moov, before its media", name, strings.Join(boxes, " "))
		}
		if video, audio := streamEnd(t, moment, "V"), streamEnd(t, moment, "a"); strings.Contains(want.carries, ", ") && math.Abs(audio-video) > 1024.0/48000 {
			t.Errorf("%s: the Moment's audio ends at %v s, want within an AAC frame of its video's end, %v s", name, audio, video)
		}
	}
}

func TestSaveNamesTheMomentAfterItsTitle(t *testing.T) {
	home, _ := newHome(t)
	clip(t, filepath.Join(home, "Downloads/Movies/Clip (2024)/Clip.mkv"), "-t", "4", "-c:v", "libx264", "-g", "48", "-keyint_min", "48", "-sc_threshold", "0", "-c:a", "aac")
	srv := serve(t, home)
	moments := filepath.Join(home, "Moments")
	before := names(t, moments)

	long := strings.Repeat("Ö", 200)
	for _, title := range []string{"AC/DC\tLive", "..Hidden", "", " . ", "Same", "Same", "Same", "Tears of Steel (2012)", long, long} {
		postSave(t, srv, map[string]any{"path": "Downloads/Movies/Clip (2024)/Clip.mkv", "start": 2.5, "end": 3.5, "title": title})
	}
	waitForSaves(t, srv)

	want := append(before, "AC⧸DC Live.mp4", "Hidden.mp4", "Clip (2024) · 0:02.mp4", "Clip (2024) · 0:02 (2).mp4",
		"Same.mp4", "Same (2).mp4", "Same (3).mp4", "Tears of Steel (2012) (2).mp4",
		strings.Repeat("Ö", 125)+".mp4", strings.Repeat("Ö", 123)+" (2).mp4")
	slices.Sort(want)
	if got := names(t, moments); !slices.Equal(got, want) {
		t.Errorf("the Moments folder holds\n%q\nwant\n%q", got, want)
	}
}

func TestSaveRemembersWhereTheMomentCameFrom(t *testing.T) {
	home, _ := newHome(t)
	every2s := []string{"-t", "6", "-c:v", "libx264", "-g", "48", "-keyint_min", "48", "-sc_threshold", "0"}
	clip(t, filepath.Join(home, "Downloads/Movies/Clip (2024)/Clip.mkv"), slices.Concat(every2s, []string{"-map", "0:v", "-map", "1:a", "-map", "1:a",
		"-c:a", "aac", "-metadata:s:a:0", "language=eng", "-metadata:s:a:1", "language=spa", "-disposition:a:0", "0", "-disposition:a:1", "default",
		"-metadata", "title=Clip: The Director's Cut", "-metadata", "comment=Ripped from the DVD"})...)
	clip(t, filepath.Join(home, "Videos/Phone.mov"), slices.Concat(every2s, []string{"-c:a", "aac", "-movflags", "use_metadata_tags",
		"-metadata", "creation_time=2020-01-01T00:00:00Z", "-metadata", "com.apple.quicktime.location.ISO6709=+41.3851+002.1734/"})...)
	clip(t, filepath.Join(home, "Videos/Screen.mp4"), slices.Concat(every2s, []string{"-an"})...)
	srv := serve(t, home)
	saves := []struct {
		path                  string
		audio                 any
		title                 string
		name, track, language string
	}{
		{"Downloads/Movies/Clip (2024)/Clip.mkv", 0, "English", "Clip (2024)", "0", "eng"},
		{"Downloads/Movies/Clip (2024)/Clip.mkv", nil, "Default", "Clip (2024)", "1", "spa"},
		{"Videos/Phone.mov", nil, "Phone", "Phone", "0", ""},
		{"Videos/Screen.mp4", nil, "Screen", "Screen", "", ""},
	}

	before := time.Now()
	for _, s := range saves {
		postSave(t, srv, map[string]any{"path": s.path, "start": 2.5, "end": 3.5, "audio": s.audio, "title": s.title})
	}
	waitForSaves(t, srv)
	after := time.Now()

	for _, s := range saves {
		src, moment := filepath.Join(home, s.path), filepath.Join(home, "Moments", s.title+".mp4")
		tags := formatTags(t, moment)
		created, err := time.Parse(time.RFC3339, tags["creation_time"])
		if err != nil || created.Before(before.Truncate(time.Second)) || created.After(after) {
			t.Errorf("%s: the Moment's creation_time is %q, want the Save's time, from %v through %v", s.title, tags["creation_time"], before, after)
		}
		frames, end := packetTimes(t, src, "V"), atOrBefore(cleanEnds(t, src), 3.5)
		for key, want := range map[string]float64{"moments.start": atOrBefore(keyframeTimes(t, src), 2.5), "moments.end": frames[slices.Index(frames, end)+1]} {
			if got, err := strconv.ParseFloat(tags[key], 64); err != nil || math.Abs(got-want) > 0.001 {
				t.Errorf("%s: the Moment's %s is %q, want %v", s.title, key, tags[key], want)
			}
		}
		for _, key := range []string{"creation_time", "moments.start", "moments.end", "major_brand", "minor_version", "compatible_brands", "encoder"} {
			delete(tags, key)
		}
		want := map[string]string{"moments.source_name": s.name, "moments.source_path": s.path}
		if s.track != "" {
			want["moments.audio_track"] = s.track
		}
		if !maps.Equal(tags, want) {
			t.Errorf("%s: the Moment's other tags are %v, want %v", s.title, tags, want)
		}
		if got := probed(t, moment, "a:0", "stream_tags=language"); s.language != "" && got != s.language {
			t.Errorf("%s: the Moment's audio is in %q, want the Source track's %q", s.title, got, s.language)
		}
	}
}

func TestSaveKeepsTheSourcesRotation(t *testing.T) {
	home, _ := newHome(t)
	plain := filepath.Join(t.TempDir(), "plain.mov")
	clip(t, plain, "-t", "4", "-c:v", "libx264", "-g", "48", "-c:a", "aac")
	ffmpeg(t, "-display_rotation", "90", "-i", plain, "-c", "copy", filepath.Join(home, "Videos/Upright.mov"))
	srv := serve(t, home)

	postSave(t, srv, map[string]any{"path": "Videos/Upright.mov", "start": 0, "end": 3, "title": "Upright"})
	waitForSaves(t, srv)

	if got := probed(t, filepath.Join(home, "Moments/Upright.mp4"), "V:0", "stream_side_data=rotation"); got != "90" {
		t.Errorf("the Moment's video turns %q degrees, want the Source's 90", got)
	}
}

func TestSaveGivesHEVCAsHvc1WithItsParameterSets(t *testing.T) {
	home, _ := newHome(t)
	hevc := []string{"-t", "4", "-c:v", "libx265", "-x265-params", "log-level=error:repeat-headers=1", "-tag:v", "hev1", "-c:a", "aac"}
	clip(t, filepath.Join(home, "Videos/hev1.mp4"), hevc...)
	clip(t, filepath.Join(home, "Videos/In-band.mp4"), hevc...)
	bareHvcC(t, filepath.Join(home, "Videos/In-band.mp4"))
	srv := serve(t, home)

	for _, name := range []string{"Videos/hev1.mp4", "Videos/In-band.mp4"} {
		postSave(t, srv, map[string]any{"path": name, "start": 0, "end": 3, "title": filepath.Base(name)})
	}
	waitForSaves(t, srv)

	for _, name := range []string{"Videos/hev1.mp4", "Videos/In-band.mp4"} {
		source, moment := filepath.Join(home, name), filepath.Join(home, "Moments", filepath.Base(name)+".mp4")
		if got := carried(t, moment); got != "hvc1, mp4a mono" {
			t.Errorf("%s: the Moment carries %s, want hvc1, mp4a mono", name, got)
		}
		if got := hvcCUnitTypes(t, moment); !slices.Contains(got, 32) || !slices.Contains(got, 33) || !slices.Contains(got, 34) {
			t.Errorf("%s: the Moment's hvcC holds NAL units of types %v, want a VPS, SPS and PPS: 32, 33 and 34", name, got)
		}
		if !run(packetHashes(t, moment, "V"), packetHashes(t, source, "V")) {
			t.Errorf("%s: the Moment's video packets aren't the Source's own", name)
		}
	}
}

func TestSaveKeepsHDR10sBoxes(t *testing.T) {
	home, _ := newHome(t)
	inStream := filepath.Join(t.TempDir(), "in-stream.mkv")
	clip(t, inStream, "-t", "4", "-c:v", "libx265", "-pix_fmt", "yuv420p10le", "-x265-params",
		"log-level=error:hdr10=1:colorprim=bt2020:transfer=smpte2084:colormatrix=bt2020nc:"+
			"master-display=G(13250,34500)B(7500,3000)R(34000,16000)WP(15635,16450)L(10000000,1):max-cll=1000,400", "-c:a", "aac")
	ffmpeg(t, "-i", inStream, "-c:v", "libx265", "-x265-params", "log-level=error", "-c:a", "copy", filepath.Join(home, "Videos/HDR10.mkv"))
	srv := serve(t, home)

	postSave(t, srv, map[string]any{"path": "Videos/HDR10.mkv", "start": 0, "end": 3, "title": "HDR10"})
	waitForSaves(t, srv)

	moment := readFile(t, filepath.Join(home, "Moments/HDR10.mp4"))
	for _, box := range []string{"colr", "mdcv", "clli"} {
		if !bytes.Contains(moment, []byte(box)) {
			t.Errorf("the Moment has no %s box, want HDR10's colour, mastering display and light level boxes", box)
		}
	}
	if got := probed(t, filepath.Join(home, "Moments/HDR10.mp4"), "V:0", "stream=color_transfer"); !strings.HasPrefix(got, "smpte2084") {
		t.Errorf("the Moment's transfer is %s, want HDR10's smpte2084", got)
	}
}

func TestSaveCopies24BitFLAC(t *testing.T) {
	home, _ := newHome(t)
	clip(t, filepath.Join(home, "Videos/FLAC.mkv"), "-t", "4", "-c:v", "libx264", "-c:a", "flac", "-sample_fmt", "s32")
	understateLargestFrame(t, filepath.Join(home, "Videos/FLAC.mkv"))
	srv := serve(t, home)

	postSave(t, srv, map[string]any{"path": "Videos/FLAC.mkv", "start": 0, "end": 3, "title": "FLAC"})
	waitForSaves(t, srv)

	source, moment := filepath.Join(home, "Videos/FLAC.mkv"), filepath.Join(home, "Moments/FLAC.mp4")
	if got := carried(t, moment); got != "avc1 8, fLaC mono 24" {
		t.Errorf("the Moment carries %s, want avc1 8, fLaC mono 24", got)
	}
	if !run(packetHashes(t, moment, "a"), packetHashes(t, source, "a")) {
		t.Errorf("the Moment's audio packets aren't the Source's own")
	}
	largest := slices.Max(packetSizes(t, moment, "a"))
	if said := largestFLACFrame(t, moment); said != 0 && said < largest {
		t.Errorf("the Moment's STREAMINFO says its largest frame is %d bytes, want %d or more, or 0 for unknown", said, largest)
	}
}

func understateLargestFrame(t *testing.T, file string) {
	t.Helper()
	contents := readFile(t, file)
	streamInfo := bytes.Index(contents, []byte("fLaC")) + 4 + 4
	copy(contents[streamInfo+7:streamInfo+10], []byte{0, 0, 100})
	if error := os.WriteFile(file, contents, 0o644); error != nil {
		t.Fatal(error)
	}
}

func largestFLACFrame(t *testing.T, file string) int {
	t.Helper()
	contents := readFile(t, file)
	streamInfo := bytes.Index(contents, []byte("dfLa")) + 4 + 4 + 4
	return int(contents[streamInfo+7])<<16 | int(contents[streamInfo+8])<<8 | int(contents[streamInfo+9])
}

func packetSizes(t *testing.T, file, spec string) []int {
	t.Helper()
	var sizes []int
	for _, field := range strings.Fields(probed(t, file, spec, "packet=size")) {
		size, error := strconv.Atoi(field)
		if error != nil {
			t.Fatal(error)
		}
		sizes = append(sizes, size)
	}
	return sizes
}

// The freed bytes become a free box, so no offset moves.
func bareHvcC(t *testing.T, file string) {
	t.Helper()
	contents := readFile(t, file)
	start := bytes.Index(contents, []byte("hvcC")) - 4
	size := int(binary.BigEndian.Uint32(contents[start:]))
	const bareSize = 8 + 23
	binary.BigEndian.PutUint32(contents[start:], bareSize)
	contents[start+bareSize-1] = 0
	binary.BigEndian.PutUint32(contents[start+bareSize:], uint32(size-bareSize))
	copy(contents[start+bareSize+4:], "free")
	if error := os.WriteFile(file, contents, 0o644); error != nil {
		t.Fatal(error)
	}
}

func hvcCUnitTypes(t *testing.T, file string) []int {
	t.Helper()
	contents := readFile(t, file)
	start := bytes.Index(contents, []byte("hvcC")) - 4
	record := contents[start+8 : start+int(binary.BigEndian.Uint32(contents[start:]))]
	var types []int
	offset := 23
	for range int(record[22]) {
		unitType, units := int(record[offset]&0x3f), int(binary.BigEndian.Uint16(record[offset+1:]))
		offset += 3
		for range units {
			types = append(types, unitType)
			offset += 2 + int(binary.BigEndian.Uint16(record[offset:]))
		}
	}
	return types
}

func TestSaveWritesADotfileUntilTheMomentIsWhole(t *testing.T) {
	home, _ := newHome(t)
	short, long := filepath.Join(t.TempDir(), "short.mkv"), filepath.Join(home, "Videos/Long.mkv")
	clip(t, short, "-t", "2", "-c:v", "libx264", "-preset", "ultrafast", "-c:a", "ac3")
	ffmpeg(t, "-stream_loop", "29", "-i", short, "-c", "copy", long)
	srv := serve(t, home)
	moments := filepath.Join(home, "Moments")
	before := names(t, moments)

	postSave(t, srv, map[string]any{"path": "Videos/Long.mkv", "start": 0, "end": 59, "title": "Long"})
	dotfile := false
	for wait := time.Now().Add(time.Minute); ; time.Sleep(time.Millisecond) {
		added := slices.DeleteFunc(names(t, moments), func(name string) bool { return slices.Contains(before, name) })
		if slices.Equal(added, []string{"Long.mp4"}) {
			break
		}
		if len(added) > 1 || len(added) == 1 && !strings.HasPrefix(added[0], ".") {
			t.Fatalf("while the Save runs, the Moments folder holds %q besides what it held, want one dotfile at most", added)
		}
		dotfile = dotfile || len(added) == 1
		if time.Now().After(wait) {
			t.Fatal("the Moment isn't in place after a minute")
		}
	}
	if !dotfile {
		t.Error("the Moments folder held no dotfile while the Save ran")
	}
	waitForSaves(t, srv)
}

func TestASaveWhoseSourceIsGoneFailsAndSaysWhy(t *testing.T) {
	home, _ := newHome(t)
	slowSource(t, home)
	clip(t, filepath.Join(home, "Videos/Gone.mkv"), "-t", "4", "-c:v", "libx264", "-g", "48", "-c:a", "aac")
	srv := serve(t, home)
	moments := filepath.Join(home, "Moments")
	before := names(t, moments)

	postSave(t, srv, map[string]any{"path": "Videos/Slow.mkv", "start": 0, "end": 59, "title": "Slow"})
	postSave(t, srv, map[string]any{"path": "Videos/Gone.mkv", "start": 1, "end": 3, "title": "Gone"})
	if err := os.Remove(filepath.Join(home, "Videos/Gone.mkv")); err != nil {
		t.Fatal(err)
	}
	gone := waitForFailure(t, srv, "Gone")

	if !strings.HasPrefix(gone.Error, "Open failed: ") || !strings.Contains(gone.Error, "no such file") {
		t.Errorf("the Save's error is %q, want the step, Open failed, and the error", gone.Error)
	}
	if got := slices.DeleteFunc(names(t, moments), func(name string) bool { return name == "Slow.mp4" }); !slices.Equal(got, before) {
		t.Errorf("the Moments folder holds %q, want only what it held, %q", got, before)
	}
}

func TestASaveThatFailsItsCheckLeavesNoFile(t *testing.T) {
	home, _ := newHome(t)
	clip(t, filepath.Join(home, "Videos/Clip.mkv"), "-t", "4", "-c:v", "libx264", "-g", "48", "-c:a", "aac")
	failChecks(t).Store(true)
	srv := serve(t, home)
	moments := filepath.Join(home, "Moments")
	before := names(t, moments)

	postSave(t, srv, map[string]any{"path": "Videos/Clip.mkv", "start": 1, "end": 3, "title": "Clip"})
	failed := waitForFailure(t, srv, "Clip")

	if want := "Check failed: ends 1 frame after the mark"; failed.Error != want {
		t.Errorf("the Save's error is %q, want %q", failed.Error, want)
	}
	if got := names(t, moments); !slices.Equal(got, before) {
		t.Errorf("the Moments folder holds %q, want only what it held, %q", got, before)
	}
	if code, _ := askSave(t, srv, http.MethodDelete, failed.ID, ""); code != http.StatusNoContent {
		t.Errorf("DELETE the failed Save: %d, want %d", code, http.StatusNoContent)
	}
	if got := listSaves(t, srv); len(got) != 0 {
		t.Errorf("after Dismiss, the server lists %+v, want no Saves", got)
	}
	if code, _ := askSave(t, srv, http.MethodDelete, failed.ID, ""); code != http.StatusNotFound {
		t.Errorf("DELETE a dismissed Save: %d, want %d", code, http.StatusNotFound)
	}
}

func TestASaveThatPanicsFailsAndTheNextIsMade(t *testing.T) {
	home, _ := newHome(t)
	clip(t, filepath.Join(home, "Videos/Clip.mkv"), "-t", "4", "-c:v", "libx264", "-g", "48", "-c:a", "aac")
	var panicked atomic.Bool
	t.Cleanup(func() { checkSave = checkMoment })
	checkSave = func(checkContext context.Context, file string, lastFrame, frameLength float64) error {
		if panicked.CompareAndSwap(false, true) {
			panic("the check broke")
		}
		return checkMoment(checkContext, file, lastFrame, frameLength)
	}
	server := serve(t, home)
	moments := filepath.Join(home, "Moments")
	before := names(t, moments)

	postSave(t, server, map[string]any{"path": "Videos/Clip.mkv", "start": 1, "end": 3, "title": "Panicked"})
	failed := waitForFailure(t, server, "Panicked")

	if want := "Save failed: the check broke"; failed.Error != want {
		t.Errorf("the Save's error is %q, want %q", failed.Error, want)
	}
	if got := names(t, moments); !slices.Equal(got, before) {
		t.Errorf("the Moments folder holds %q, want only what it held, %q", got, before)
	}
	postSave(t, server, map[string]any{"path": "Videos/Clip.mkv", "start": 1, "end": 3, "title": "After"})
	eventually(t, "the Save After to be made", func() ([]string, bool) {
		current := names(t, moments)
		return current, slices.Contains(current, "After.mp4")
	})
}

func TestAVP9SaveWithoutAGPUFailsWithTheEncodersError(t *testing.T) {
	home, _ := newHome(t)
	clip(t, filepath.Join(home, "Downloads/metube/VP9 [aqz-KE-bpKQ].webm"), "-t", "4", "-c:v", "libvpx-vp9", "-deadline", "realtime", "-cpu-used", "8", "-c:a", "libopus")
	server := serve(t, home)
	moments := filepath.Join(home, "Moments")
	before := names(t, moments)

	postSave(t, server, map[string]any{"path": "Downloads/metube/VP9 [aqz-KE-bpKQ].webm", "start": 1, "end": 3, "title": "VP9"})
	failed := waitForFailure(t, server, "VP9")

	if want := "Write failed: Error parsing global options: Invalid argument"; failed.Error != want {
		t.Errorf("the Save's error is %q, want FFmpeg's on finding no GPU, %q", failed.Error, want)
	}
	if got := names(t, moments); !slices.Equal(got, before) {
		t.Errorf("the Moments folder holds %q, want only what it held, %q", got, before)
	}
}

func TestRetryRunsTheSameSaveAgainAtTheBackOfTheLine(t *testing.T) {
	home, _ := newHome(t)
	slowSource(t, home)
	clip(t, filepath.Join(home, "Videos/Tracks.mkv"), "-t", "4", "-c:v", "libx264", "-g", "48", "-map", "0:v", "-map", "1:a", "-map", "1:a", "-c:a", "aac")
	fail := failChecks(t)
	fail.Store(true)
	srv := serve(t, home)
	same := map[string]any{"path": "Videos/Tracks.mkv", "start": 2.5, "end": 3.5, "audio": 1}

	first := map[string]any{"title": "First"}
	maps.Copy(first, same)
	postSave(t, srv, first)
	failed := waitForFailure(t, srv, "First")
	fail.Store(false)
	postSave(t, srv, map[string]any{"path": "Videos/Slow.mkv", "start": 0, "end": 59, "title": "Slow"})
	second := map[string]any{"title": "Second"}
	maps.Copy(second, same)
	postSave(t, srv, second)
	waiting := listSaves(t, srv)[1]

	if code, retried := askSave(t, srv, http.MethodPost, failed.ID, "/retry"); code != http.StatusOK || retried.ID != failed.ID || retried.State != "waiting" || retried.Start != 2.5 || retried.End != 3.5 {
		t.Fatalf("POST retry of the failed Save: %d %+v, want %d and the Save waiting, with its id and its marks", code, retried, http.StatusOK)
	}
	var line []string
	for _, s := range listSaves(t, srv) {
		line = append(line, s.Title+" "+s.State)
	}
	if want := []string{"Slow saving", "Second waiting", "First waiting"}; !slices.Equal(line, want) {
		t.Errorf("after Retry, the server lists %q, want %q", line, want)
	}
	if code, _ := askSave(t, srv, http.MethodPost, waiting.ID, "/retry"); code != http.StatusConflict {
		t.Errorf("POST retry of a waiting Save: %d, want %d", code, http.StatusConflict)
	}
	if code, _ := askSave(t, srv, http.MethodDelete, waiting.ID, ""); code != http.StatusConflict {
		t.Errorf("DELETE a waiting Save: %d, want %d", code, http.StatusConflict)
	}
	waitForSaves(t, srv)

	again, other := formatTags(t, filepath.Join(home, "Moments/First.mp4")), formatTags(t, filepath.Join(home, "Moments/Second.mp4"))
	for _, key := range []string{"moments.source_path", "moments.start", "moments.end", "moments.audio_track"} {
		if again[key] != other[key] {
			t.Errorf("the retried Moment's %s is %q, want the same Save's %q", key, again[key], other[key])
		}
	}
}

func TestRefusesASaveThatIsntJSONOrWhoseMarksSourceOrAudioTrackAreWrong(t *testing.T) {
	home, _ := newHome(t)
	clip(t, filepath.Join(home, "Videos/Clip.mkv"), "-t", "1", "-c:v", "libx264", "-c:a", "aac")
	server := serve(t, home)

	for body, want := range map[string]int{
		``:         http.StatusBadRequest,
		`not JSON`: http.StatusBadRequest,
		`{"path":"Videos/Clip.mkv","start":1,"end":0}`:            http.StatusBadRequest,
		`{"path":"Videos/Missing.mkv","start":0,"end":1}`:         http.StatusNotFound,
		`{"path":"Videos/Clip.mkv","start":0,"end":1,"audio":-1}`: http.StatusBadRequest,
		`{"path":"Videos/Clip.mkv","start":0,"end":1,"audio":1}`:  http.StatusBadRequest,
	} {
		if got, _ := ask(t, server, http.MethodPost, "/api/saves", body); got != want {
			t.Errorf("POST /api/saves `%s`: %d, want %d", body, got, want)
		}
	}
}

func TestRefusesASaveOfASourceWithNoVideoAsTheStreamDoes(t *testing.T) {
	home, _ := newHome(t)
	clip(t, filepath.Join(home, "Videos/Song.mp4"), "-t", "1", "-vn", "-c:a", "aac")
	server := serve(t, home)

	statusCode, why := ask(t, server, http.MethodPost, "/api/saves", `{"path":"Videos/Song.mp4","start":0,"end":1}`)
	if want := "The Trimmer can't play this Source: it has no video.\n"; statusCode != http.StatusUnprocessableEntity || why != want {
		t.Errorf("POST /api/saves of a Source with no video: %d %q, want %d %q", statusCode, why, http.StatusUnprocessableEntity, want)
	}
	if listed := listSaves(t, server); len(listed) != 0 {
		t.Errorf("GET /api/saves lists %+v, want no Save", listed)
	}
}

func TestASaveOfASourceThatWontOpenIsNotFoundWhateverTheReason(t *testing.T) {
	home, _ := newHome(t)
	server := serve(t, home)

	for _, sourcePath := range []string{"Downloads/Movies/Escape/Tears.of.Steel.2012.Remux.mkv", "Videos/Holiday.MOV/Inside.mkv"} {
		body := `{"path":"` + sourcePath + `","start":0,"end":1}`
		if got, _ := ask(t, server, http.MethodPost, "/api/saves", body); got != http.StatusNotFound {
			t.Errorf("POST /api/saves `%s`: %d, want %d", body, got, http.StatusNotFound)
		}
	}
}

func TestRefusesASaveOfMoreThanOneMiB(t *testing.T) {
	server := serve(t, emptyLibrary(t))

	oversized := `{"path":"Videos/Missing.mkv","start":0,"end":1,"title":"` + strings.Repeat("a", 1<<20) + `"}`
	if got, _ := ask(t, server, http.MethodPost, "/api/saves", oversized); got != http.StatusRequestEntityTooLarge {
		t.Errorf("POST /api/saves of more than 1 MiB: %d, want %d", got, http.StatusRequestEntityTooLarge)
	}
}

func TestASaveIDThatIsntANumberIsRefusedAndRetryOfAnUnknownSaveIsNotFound(t *testing.T) {
	server := serve(t, emptyLibrary(t))

	for method, route := range map[string]string{http.MethodPost: "/api/saves/first/retry", http.MethodDelete: "/api/saves/first"} {
		if got, _ := ask(t, server, method, route, ""); got != http.StatusBadRequest {
			t.Errorf("%s %s: %d, want %d", method, route, got, http.StatusBadRequest)
		}
	}
	if got, _ := askSave(t, server, http.MethodPost, 1, "/retry"); got != http.StatusNotFound {
		t.Errorf("POST retry of a Save never asked for: %d, want %d", got, http.StatusNotFound)
	}
}

func TestTheServerSaysHowEachSaveIsGoing(t *testing.T) {
	home, _ := newHome(t)
	slowSource(t, home)
	clip(t, filepath.Join(home, "Videos/Gone.mkv"), "-t", "4", "-c:v", "libx264", "-g", "48", "-c:a", "aac")
	server := serve(t, home)

	postSave(t, server, map[string]any{"path": "Videos/Slow.mkv", "start": 0, "end": 59, "title": "Slow"})
	postSave(t, server, map[string]any{"path": "Videos/Gone.mkv", "start": 1, "end": 3, "title": "Gone"})
	if failure := os.Remove(filepath.Join(home, "Videos/Gone.mkv")); failure != nil {
		t.Fatal(failure)
	}
	said := map[string][]string{}
	eventually(t, "the list to say Gone failed", func() (map[string][]string, bool) {
		for _, listed := range listSaves(t, server) {
			state := listed.State
			if state == "saving" {
				state += fmt.Sprintf(" %d%%", listed.Percent)
			}
			if history := said[listed.Title]; len(history) == 0 || history[len(history)-1] != state {
				said[listed.Title] = append(history, state)
			}
		}
		return said, slices.Contains(said["Gone"], "failed")
	})

	if gone := said["Gone"]; gone[0] != "waiting" {
		t.Errorf("the list said of the Save behind the slow one %q, want waiting first", gone)
	}
	var percents []int
	for _, state := range said["Slow"] {
		var percent int
		if _, failure := fmt.Sscanf(state, "saving %d%%", &percent); failure == nil {
			percents = append(percents, percent)
		}
	}
	if len(percents) < 3 || !slices.IsSorted(percents) || percents[len(percents)-1] > 100 {
		t.Errorf("the list said of the slow Save %q, want a percentage rising three times or more, to 100 at most", said["Slow"])
	}
}

func TestTheServerNamesEachSavesSource(t *testing.T) {
	home, _ := newHome(t)
	slowSource(t, home)
	movie := "Downloads/Movies/Tears of Steel (2012)/Tears.of.Steel.2012.1080p.BluRay.x264.mkv"
	clip(t, filepath.Join(home, movie), "-t", "4", "-c:v", "libx264", "-g", "48", "-c:a", "aac", "-y")
	server := serve(t, home)

	postSave(t, server, map[string]any{"path": "Videos/Slow.mkv", "start": 0, "end": 59, "title": "Slow", "sourceName": "Not this"})
	postSave(t, server, map[string]any{"path": movie, "start": 1, "end": 3, "title": "Movie"})

	named := map[string]string{}
	for _, listed := range listSaves(t, server) {
		named[listed.Title] = listed.SourceName
	}
	if want := map[string]string{"Slow": "Slow", "Movie": "Tears of Steel (2012)"}; !maps.Equal(named, want) {
		t.Errorf("the list named the Saves' Sources %q, want %q", named, want)
	}
}

func TestASavePostedWithARetrimsFieldsIsAPlainSaveBesideTheMomentItNames(t *testing.T) {
	home, _ := newHome(t)
	slowSource(t, home)
	clip(t, filepath.Join(home, "Videos/Clip.mkv"), "-t", "4", "-c:v", "libx264", "-g", "48", "-c:a", "aac")
	server := serve(t, home)
	postSave(t, server, map[string]any{"path": "Videos/Clip.mkv", "start": 1, "end": 3, "title": "Named"})
	waitForSaves(t, server)
	named := filepath.Join(home, "Moments/Named.mp4")
	before := readFile(t, named)
	info, statError := os.Stat(named)
	if statError != nil {
		t.Fatal(statError)
	}
	var library []libraryMoment
	readJSON(t, []byte(get(t, server.URL+"/api/moments", "application/json")), &library)
	identity := library[slices.IndexFunc(library, func(listed libraryMoment) bool { return listed.Title == "Named" })].Identity

	postSave(t, server, map[string]any{"path": "Videos/Slow.mkv", "start": 0, "end": 59, "title": "Slow"})
	postSave(t, server, map[string]any{"path": "Videos/Clip.mkv", "start": 2, "end": 3, "audio": 0, "title": "Beside",
		"replaces": identity, "inode": info.Sys().(*syscall.Stat_t).Ino, "percent": 50})
	listedSaves := listSaves(t, server)
	var kept []listedSave
	readJSON(t, readFile(t, filepath.Join(appData(home), "saves.json")), &kept)
	isBeside := func(each listedSave) bool { return each.Title == "Beside" }

	keptIndex := slices.IndexFunc(kept, isBeside)
	if keptIndex < 0 {
		t.Fatalf("saves.json keeps %+v, want a Save titled Beside", kept)
	}
	firstTrack := 0
	plain := listedSave{ID: kept[keptIndex].ID, Path: "Videos/Clip.mkv", Start: 2, End: 3, Audio: &firstTrack, Title: "Beside", State: "waiting"}
	if !reflect.DeepEqual(kept[keptIndex], plain) {
		t.Errorf("saves.json keeps the Save as %+v, want a plain Save, %+v", kept[keptIndex], plain)
	}
	listedIndex := slices.IndexFunc(listedSaves, isBeside)
	if listedIndex < 0 {
		t.Fatalf("the server lists %+v, want a Save titled Beside", listedSaves)
	}
	plain.SourceName = "Clip"
	if !reflect.DeepEqual(listedSaves[listedIndex], plain) {
		t.Errorf("the server lists the Save as %+v, want a plain Save, %+v", listedSaves[listedIndex], plain)
	}
	waitForSaves(t, server)
	if got, want := names(t, filepath.Join(home, "Moments")), []string{"Beside.mp4", "Named.mp4", "Slow.mp4", "Tears of Steel (2012).mp4"}; !slices.Equal(got, want) {
		t.Errorf("the Moments folder holds %q, want %q", got, want)
	}
	if !bytes.Equal(readFile(t, named), before) {
		t.Error("the Moment the Save named changed, want it as it was, byte for byte")
	}
}

func TestCheckFindsAMomentThatIsntAsPlanned(t *testing.T) {
	dir := t.TempDir()
	moment, cut := filepath.Join(dir, "moment.mp4"), filepath.Join(dir, "cut.mp4")
	clip(t, moment, "-t", "4", "-c:v", "libx264", "-g", "48", "-an")
	ffmpeg(t, "-i", moment, "-ss", "0.5", "-c", "copy", "-copyinkf", cut)
	frameLength := 1.0 / 24

	for _, check := range []struct {
		file      string
		lastFrame float64
		want      string
	}{
		{moment, 95 * frameLength, ""},
		{moment, 94 * frameLength, "ends 1 frame after the mark"},
		{moment, 98 * frameLength, "ends 3 frames before the mark"},
		{cut, 83 * frameLength, "starts on a frame that isn't a keyframe"},
	} {
		err := checkMoment(t.Context(), check.file, check.lastFrame, frameLength)
		if got := fmt.Sprint(err); check.want == "" && err != nil || check.want != "" && got != check.want {
			t.Errorf("checkMoment(%s, last frame at %v s) is %v, want %q", filepath.Base(check.file), check.lastFrame, err, check.want)
		}
	}
}

func slowSource(t *testing.T, home string) {
	t.Helper()
	short := filepath.Join(t.TempDir(), "short.mkv")
	clip(t, short, "-t", "2", "-c:v", "libx264", "-preset", "ultrafast", "-c:a", "ac3")
	ffmpeg(t, "-stream_loop", "29", "-i", short, "-c", "copy", filepath.Join(home, "Videos/Slow.mkv"))
}

func failChecks(t *testing.T) *atomic.Bool {
	t.Helper()
	var fail atomic.Bool
	t.Cleanup(func() { checkSave = checkMoment })
	checkSave = func(ctx context.Context, file string, lastFrame, frameLength float64) error {
		if fail.Load() {
			return errors.New("ends 1 frame after the mark")
		}
		return checkMoment(ctx, file, lastFrame, frameLength)
	}
	return &fail
}

type listedSave struct {
	ID         int     `json:"id"`
	Path       string  `json:"path"`
	Start      float64 `json:"start"`
	End        float64 `json:"end"`
	Audio      *int    `json:"audio,omitempty"`
	Title      string  `json:"title"`
	State      string  `json:"state"`
	Error      string  `json:"error,omitempty"`
	Percent    int     `json:"percent,omitempty"`
	Replaces   string  `json:"replaces,omitempty"`
	Inode      uint64  `json:"inode,omitempty"`
	SourceName string  `json:"sourceName"`
}

func listSaves(t *testing.T, srv *httptest.Server) []listedSave {
	t.Helper()
	var saves []listedSave
	readJSON(t, []byte(get(t, srv.URL+"/api/saves", "application/json")), &saves)
	return saves
}

func waitForFailure(t *testing.T, server *httptest.Server, title string) listedSave {
	t.Helper()
	failed := func(listed listedSave) bool { return listed.Title == title && listed.State == "failed" }
	listedSaves := eventually(t, "the Save "+title+" to fail", func() ([]listedSave, bool) {
		current := listSaves(t, server)
		return current, slices.ContainsFunc(current, failed)
	})
	return listedSaves[slices.IndexFunc(listedSaves, failed)]
}

func askSave(t *testing.T, server *httptest.Server, method string, id int, path string) (int, listedSave) {
	t.Helper()
	statusCode, answer := ask(t, server, method, fmt.Sprintf("/api/saves/%d%s", id, path), "")
	var answered listedSave
	readAnswer(t, statusCode, answer, &answered)
	return statusCode, answered
}

func postSave(t *testing.T, server *httptest.Server, wanted map[string]any) {
	t.Helper()
	body, failure := json.Marshal(wanted)
	if failure != nil {
		t.Fatal(failure)
	}
	statusCode, answer := ask(t, server, http.MethodPost, "/api/saves", string(body))
	if statusCode != http.StatusAccepted {
		t.Fatalf("POST /api/saves %s: %d: %s", body, statusCode, answer)
	}
	var asked, added listedSave
	readJSON(t, body, &asked)
	readJSON(t, []byte(answer), &added)
	if added.ID == 0 || added.State != "waiting" || added.Start != asked.Start || added.End != asked.End {
		t.Fatalf("POST /api/saves %s answers %+v, want the Save waiting, with an id and its marks", body, added)
	}
}

func waitForSaves(t *testing.T, server *httptest.Server) {
	t.Helper()
	eventually(t, "no Save on its way", func() ([]listedSave, bool) {
		current := listSaves(t, server)
		if failed := slices.IndexFunc(current, func(listed listedSave) bool { return listed.State == "failed" }); failed >= 0 {
			t.Fatalf("the Save %q failed: %s", current[failed].Title, current[failed].Error)
		}
		return current, len(current) == 0
	})
}

func atOrBefore(times []float64, time float64) float64 {
	latest := times[0]
	for _, t := range times {
		if t <= time {
			latest = t
		}
	}
	return latest
}

func chosen(audio any) any {
	if audio == nil {
		return 0
	}
	return audio
}

func firstPacket(t *testing.T, file string) string {
	t.Helper()
	out, err := exec.Command("ffprobe", "-v", "error", "-select_streams", "V:0", "-read_intervals", "%+#1",
		"-show_entries", "packet=pts_time,flags", "-of", "csv=p=0", file).Output()
	if err != nil {
		t.Fatalf("ffprobe %s: %v", file, err)
	}
	return strings.TrimSpace(string(out))
}

func shownTimes(t *testing.T, file string) []float64 {
	t.Helper()
	out, err := exec.Command("ffprobe", "-v", "error", "-select_streams", "V:0",
		"-show_entries", "packet=pts_time,flags", "-of", "csv=p=0", file).Output()
	if err != nil {
		t.Fatalf("ffprobe %s: %v", file, err)
	}
	var times []float64
	for line := range strings.FieldsSeq(string(out)) {
		pts, flags, _ := strings.Cut(line, ",")
		if strings.Contains(flags, "D") {
			continue
		}
		time, err := strconv.ParseFloat(pts, 64)
		if err != nil {
			t.Fatalf("ffprobe %s: %v", file, err)
		}
		times = append(times, time)
	}
	slices.Sort(times)
	return times
}

func streamEnd(t *testing.T, file, spec string) float64 {
	t.Helper()
	out, err := exec.Command("ffprobe", "-v", "error", "-select_streams", spec+":0",
		"-show_entries", "packet=pts_time,duration_time,flags", "-of", "csv=p=0", file).Output()
	if err != nil {
		t.Fatalf("ffprobe %s: %v", file, err)
	}
	end := math.Inf(-1)
	for line := range strings.FieldsSeq(string(out)) {
		fields := strings.Split(line, ",")
		pts, err1 := strconv.ParseFloat(fields[0], 64)
		duration, err2 := strconv.ParseFloat(fields[1], 64)
		if err1 != nil || err2 != nil || strings.Contains(fields[2], "D") {
			continue
		}
		end = max(end, pts+duration)
	}
	return end
}

func packetHashes(t *testing.T, file, spec string) []string {
	t.Helper()
	if !strings.Contains(spec, ":") {
		spec += ":0"
	}
	out, err := exec.Command("ffmpeg", "-v", "error", "-i", file, "-map", "0:"+spec, "-c", "copy", "-f", "framemd5", "-").Output()
	if err != nil {
		t.Fatalf("ffmpeg %s: %v", file, err)
	}
	var hashes []string
	for line := range strings.Lines(string(out)) {
		if !strings.HasPrefix(line, "#") {
			hashes = append(hashes, strings.TrimSpace(strings.Split(line, ",")[5]))
		}
	}
	return hashes
}

func formatTags(t *testing.T, file string) map[string]string {
	t.Helper()
	out, err := exec.Command("ffprobe", "-v", "error", "-show_entries", "format_tags", "-of", "json", file).Output()
	if err != nil {
		t.Fatalf("ffprobe %s: %v", file, err)
	}
	var probe struct {
		Format struct{ Tags map[string]string }
	}
	if err := json.Unmarshal(out, &probe); err != nil {
		t.Fatalf("ffprobe %s: %v", file, err)
	}
	return probe.Format.Tags
}

func probed(t *testing.T, file, spec, entries string) string {
	t.Helper()
	out, err := exec.Command("ffprobe", "-v", "error", "-select_streams", spec, "-show_entries", entries, "-of", "csv=p=0", file).Output()
	if err != nil {
		t.Fatalf("ffprobe %s: %v", file, err)
	}
	return strings.TrimSpace(string(out))
}

func readFile(t *testing.T, file string) []byte {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func run(part, whole []string) bool {
	return len(part) > 0 && strings.Contains(" "+strings.Join(whole, " ")+" ", " "+strings.Join(part, " ")+" ")
}

func TestStartingRemovesHalfWrittenMomentsOnly(t *testing.T) {
	home, _ := newHome(t)
	moments := filepath.Join(home, "Moments")
	for _, name := range []string{".saving-1.mp4", ".DS_Store"} {
		if err := os.WriteFile(filepath.Join(moments, name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	serve(t, home)

	if got, want := names(t, moments), []string{".DS_Store", "Tears of Steel (2012).mp4"}; !slices.Equal(got, want) {
		t.Errorf("once started, the Moments folder holds %q, want %q", got, want)
	}
}

func TestSavesSurviveARestart(t *testing.T) {
	for _, stop := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
		t.Run(stop.String(), func(t *testing.T) {
			home, _ := newHome(t)
			slowSource(t, home)
			clip(t, filepath.Join(home, "Videos/Clip.mkv"), "-t", "4", "-c:v", "libx264", "-g", "48", "-c:a", "aac")
			truncated := filepath.Join(home, "Videos/Truncated.mp4")
			clip(t, truncated, "-t", "4", "-c:v", "libx264", "-g", "48", "-c:a", "aac", "-movflags", "+faststart")
			if failure := os.Truncate(truncated, int64(len(readFile(t, truncated))/2)); failure != nil {
				t.Fatal(failure)
			}
			moments := filepath.Join(home, "Moments")
			before := names(t, moments)
			listener, failure := net.Listen("tcp", "127.0.0.1:0")
			if failure != nil {
				t.Fatal(failure)
			}
			address := listener.Addr().String()
			listener.Close()
			server := &httptest.Server{URL: "http://" + address}
			process := startServer(t, home, address)

			postSave(t, server, map[string]any{"path": "Videos/Truncated.mp4", "start": 1, "end": 3, "title": "Failed"})
			postSave(t, server, map[string]any{"path": "Videos/Slow.mkv", "start": 0, "end": 59, "title": "Slow"})
			postSave(t, server, map[string]any{"path": "Videos/Clip.mkv", "start": 1, "end": 3, "title": "Third"})
			postSave(t, server, map[string]any{"path": "Videos/Clip.mkv", "start": 2, "end": 3, "title": "Fourth"})
			var made []listedSave
			for wait := time.Now().Add(time.Minute); ; time.Sleep(time.Millisecond) {
				made = listSaves(t, server)
				if len(made) == 4 && made[0].State == "failed" && made[1].State == "saving" && made[1].Percent > 0 {
					break
				}
				if time.Now().After(wait) {
					t.Fatalf("after a minute, the server lists %+v, want the first failed and the second saving", made)
				}
			}
			stopServer(t, process, stop)
			if added := slices.DeleteFunc(names(t, moments), func(name string) bool { return slices.Contains(before, name) }); len(added) != 1 || !strings.HasPrefix(added[0], ".") {
				t.Fatalf("stopped during the second Save, the Moments folder holds %q besides what it held, want its dotfile", added)
			}
			startServer(t, home, address)

			restarted := listSaves(t, server)
			if len(restarted) != 4 {
				t.Fatalf("after the restart, the server lists %+v, want the four Saves", restarted)
			}
			for i, want := range []string{"failed", "saving", "waiting", "waiting"} {
				// The second can still be waiting for the worker.
				if got := restarted[i]; got.ID != made[i].ID || got.Title != made[i].Title || got.State != want && !(i == 1 && got.State == "waiting") {
					t.Errorf("after the restart, Save %d is %+v, want %+v %s", i+1, got, made[i], want)
				}
			}
			restarted = eventually(t, "the failed Save alone", func() ([]listedSave, bool) {
				current := listSaves(t, server)
				return current, len(current) <= 1
			})
			if restarted[0].ID != made[0].ID || restarted[0].State != "failed" {
				t.Errorf("once the rest are done, the server lists %+v, want the failed one, %+v", restarted, made[0])
			}
			if got, want := slices.DeleteFunc(names(t, moments), func(name string) bool { return slices.Contains(before, name) }), []string{"Fourth.mp4", "Slow.mp4", "Third.mp4"}; !slices.Equal(got, want) {
				t.Errorf("the Moments folder holds %q besides what it held, want %q", got, want)
			}
		})
	}
}

func startServer(t *testing.T, home, address string) *exec.Cmd {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data := appData(home)
	if err := os.MkdirAll(data, 0o755); err != nil {
		t.Fatal(err)
	}
	server := exec.Command(executable, "-test.run=^$")
	server.Env = append(os.Environ(), "MOMENTS_TEST_SERVER=1", "MOMENTS_HOME="+home, "MOMENTS_DATA="+data, "MOMENTS_ADDR="+address)
	server.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	output := &bytes.Buffer{}
	server.Stdout, server.Stderr = output, output
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stopServer(t, server, syscall.SIGKILL)
		if t.Failed() {
			t.Logf("the server's log:\n%s", output)
		}
	})
	for wait := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if response, err := http.Get("http://" + address + "/api/mounts"); err == nil {
			response.Body.Close()
			return server
		}
		if time.Now().After(wait) {
			t.Fatalf("the server doesn't answer after 10 s:\n%s", output)
		}
	}
}

func stopServer(t *testing.T, server *exec.Cmd, signal syscall.Signal) {
	t.Helper()
	if server.ProcessState != nil {
		return
	}
	if err := server.Process.Signal(signal); err != nil {
		t.Fatal(err)
	}
	server.Wait()
	syscall.Kill(-server.Process.Pid, syscall.SIGKILL)
}

func TestUnreadableSavesAreSetAside(t *testing.T) {
	home, _ := newHome(t)
	data := appData(home)
	if err := os.MkdirAll(data, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "saves.json"), []byte(`[{"id":1,"pa`), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := serve(t, home)

	if got := listSaves(t, srv); len(got) != 0 {
		t.Errorf("with saves.json cut short, the server lists %+v, want no Saves", got)
	}
	if got := string(readFile(t, filepath.Join(data, "saves.json.unreadable"))); got != `[{"id":1,"pa` {
		t.Errorf("saves.json.unreadable holds %q, want what saves.json held", got)
	}
}

func TestSavesInTheSavesFileAreSavedOrStayFailedAfterAStart(t *testing.T) {
	home, _ := newHome(t)
	clip(t, filepath.Join(home, "Videos/Clip.mkv"), "-t", "6", "-c:v", "libx264", "-bf", "0", "-g", "48", "-keyint_min", "48", "-sc_threshold", "0",
		"-map", "0:v", "-map", "1:a", "-map", "1:a", "-c:a", "aac")
	file := filepath.Join(appData(home), "saves.json")
	if failure := os.MkdirAll(filepath.Dir(file), 0o755); failure != nil {
		t.Fatal(failure)
	}
	kept := `[{"id":1764930000001,"path":"Videos/Clip.mkv","start":2.5,"end":3.5,"audio":1,"title":"Kept","state":"waiting"},` +
		`{"id":1764930000002,"path":"Videos/Clip.mkv","start":0.5,"end":1.5,"title":"Interrupted","state":"saving","percent":60},` +
		`{"id":1764930000003,"path":"Videos/Clip.mkv","start":2.5,"end":3.5,"title":"Failed","state":"failed","error":"Check failed: ends 1 frame after the mark","percent":94},` +
		`{"id":1764930000004,"path":"Videos/Clip.mkv","start":0.5,"end":1.5,"audio":0,"title":"Gone","state":"waiting","replaces":"2026-01-02T03:04:05.000000Z","inode":12345}]`
	if failure := os.WriteFile(file, []byte(kept), 0o644); failure != nil {
		t.Fatal(failure)
	}
	server := serve(t, home)
	waitForFailure(t, server, "Gone")

	var library []libraryMoment
	readJSON(t, []byte(get(t, server.URL+"/api/moments", "application/json")), &library)
	index := slices.IndexFunc(library, func(listed libraryMoment) bool { return listed.Title == "Kept" })
	if index < 0 || !slices.ContainsFunc(library, func(listed libraryMoment) bool { return listed.Title == "Interrupted" }) {
		t.Fatalf("the Library lists %+v, want the Moments of the Saves kept waiting and saving", library)
	}
	if listed := library[index]; listed.SourcePath != "Videos/Clip.mkv" || listed.Start != 2 || math.Abs(listed.End-85.0/24) > 0.001 || listed.AudioTrack == nil || *listed.AudioTrack != 1 {
		t.Errorf("the Library lists the Moment as %+v, want it from Videos/Clip.mkv, 2 s to %v s, with the second audio track", listed, 85.0/24)
	}
	firstTrack := 0
	want := []listedSave{
		{ID: 1764930000003, Path: "Videos/Clip.mkv", Start: 2.5, End: 3.5, Title: "Failed", State: "failed", Error: "Check failed: ends 1 frame after the mark", Percent: 94},
		{ID: 1764930000004, Path: "Videos/Clip.mkv", Start: 0.5, End: 1.5, Audio: &firstTrack, Title: "Gone", State: "failed", Error: "Open failed: the Moment re-trimmed is gone", Replaces: "2026-01-02T03:04:05.000000Z", Inode: 12345},
	}
	var rewritten []listedSave
	readJSON(t, readFile(t, file), &rewritten)
	if !reflect.DeepEqual(rewritten, want) {
		t.Errorf("once started saves.json holds %s, want the failed Save as it was and the re-trim failed, its Moment gone", readFile(t, file))
	}
	for i := range want {
		want[i].SourceName = "Clip"
	}
	if listed := listSaves(t, server); !reflect.DeepEqual(listed, want) {
		t.Errorf("the server lists the Saves %+v, want those in saves.json, each with its Source's name", listed)
	}
}

func TestAKeptSaveWithANegativeAudioTrackFails(t *testing.T) {
	home, _ := newHome(t)
	clip(t, filepath.Join(home, "Videos/Clip.mkv"), "-t", "4", "-c:v", "libx264", "-g", "48", "-c:a", "aac")
	file := filepath.Join(appData(home), "saves.json")
	if failure := os.MkdirAll(filepath.Dir(file), 0o755); failure != nil {
		t.Fatal(failure)
	}
	kept := `[{"id":1764930000001,"path":"Videos/Clip.mkv","start":1,"end":3,"audio":-1,"title":"Negative","state":"waiting"}]`
	if failure := os.WriteFile(file, []byte(kept), 0o644); failure != nil {
		t.Fatal(failure)
	}
	server := serve(t, home)

	if failed := waitForFailure(t, server, "Negative"); failed.Error != "Read failed: the audio track chosen is gone" {
		t.Errorf("the Save's error is %q, want the track's, Read failed: the audio track chosen is gone", failed.Error)
	}
}
