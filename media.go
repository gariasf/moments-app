package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
)

type probe struct {
	DurationSeconds float64      `json:"duration"`
	Codecs          string       `json:"codecs,omitempty"`
	FrameRate       float64      `json:"frameRate,omitempty"`
	CantPlay        string       `json:"cantPlay,omitempty"`
	AudioTracks     []audioTrack `json:"audioTracks,omitempty"`
}

type audioTrack struct {
	Language string `json:"language,omitempty"`
	Codec    string `json:"codec"`
	Channels int    `json:"channels"`
	Default  bool   `json:"default,omitempty"`
}

var audioCodecs = map[string]string{"ac3": "AC-3", "eac3": "E-AC-3", "truehd": "TrueHD", "opus": "Opus", "vorbis": "Vorbis"}

type probedStream struct {
	Index       int     `json:"index"`
	Type        string  `json:"codec_type"`
	Codec       string  `json:"codec_name"`
	LongName    string  `json:"codec_long_name"`
	Tag         string  `json:"codec_tag_string"`
	Profile     string  `json:"profile"`
	Channels    int     `json:"channels"`
	Bits        int     `json:"bits_per_raw_sample,string"`
	BFrames     int     `json:"has_b_frames"`
	Transfer    string  `json:"color_transfer"`
	Start       float64 `json:"start_time,string"`
	Disposition struct {
		Default     int `json:"default"`
		AttachedPic int `json:"attached_pic"`
	} `json:"disposition"`
	Tags struct {
		Language string `json:"language"`
	} `json:"tags"`
	AvgFrameRate  string `json:"avg_frame_rate"`
	BaseFrameRate string `json:"r_frame_rate"`

	ExtradataBytes int `json:"extradata_size"`

	Width       int    `json:"width"`
	Height      int    `json:"height"`
	PixelFormat string `json:"pix_fmt"`
	SampleRate  int    `json:"sample_rate,string"`
	BitRate     int    `json:"bit_rate,string"`
}

func (stream probedStream) frameLengthSeconds() float64 {
	return 1 / cmp.Or(fraction(stream.AvgFrameRate), fraction(stream.BaseFrameRate))
}

type source struct {
	durationSeconds  float64
	video, audio     *probedStream
	tracks           []probedStream
	seekEarlySeconds float64
}

var (
	avcProfiles = map[string]bool{"Constrained Baseline": true, "Baseline": true, "Main": true, "High": true, "High 10": true}
	aacProfiles = map[string]bool{"LC": true, "HE-AAC": true, "HE-AACv2": true}
)

func untouched(stream probedStream) bool {
	switch stream.Codec {
	case "h264":
		return avcProfiles[stream.Profile]
	case "aac":
		return aacProfiles[stream.Profile]
	}
	return stream.Codec == "hevc" || stream.Codec == "av1" || stream.Codec == "opus" || stream.Codec == "flac"
}

var aacLayouts = map[int]string{6: "5.1", 7: "7.1", 8: "7.1"}

func momentAudio(audio probedStream) []string {
	if untouched(audio) {
		return []string{"-c:a", "copy"}
	}
	channels, layout := audio.Channels, aacLayouts[audio.Channels]
	if layout == "7.1" {
		channels = 8
	}
	options := []string{"-c:a", "aac", "-b:a", fmt.Sprint(128*channels, "k")}
	if layout != "" {
		options = append(options, "-ch_layout", layout)
	}
	return options
}

func copyVideo(video probedStream) []string {
	if video.Codec == "hevc" && video.Tag != "hev1" {
		return []string{"-c:v", "copy", "-tag:v", "hvc1"}
	}
	return []string{"-c:v", "copy"}
}

func momentVideo(video probedStream) []string {
	if !untouched(video) {
		return []string{"-vf", "format=p010le,hwupload", "-c:v", "hevc_vaapi", "-low_power", "1", "-rc_mode", "CQP", "-qp", "22",
			"-profile:v", "main10", "-tag:v", "hvc1", "-fps_mode", "passthrough"}
	}
	if video.Codec != "hevc" {
		return []string{"-c:v", "copy"}
	}
	options := []string{"-c:v", "copy", "-tag:v", "hvc1"}
	if video.ExtradataBytes <= 23 {
		options = append(options, "-bsf:v", "hevc_mp4toannexb")
	}
	return options
}

// FFmpeg reads the file the server opened and checked, as its first extra file: a path could lead elsewhere by then.
const input = "file:/dev/fd/3"

// ponytail: never forgets a Source, a few hundred Sources in Home; an LRU if that grows.
var sourceReads sync.Map

type readKey struct {
	path                           string
	sizeBytes, modifiedNanoseconds int64
}

func readSource(callContext context.Context, opened *os.File) (source, error) {
	info, statError := opened.Stat()
	if statError != nil {
		return source{}, statError
	}
	key := readKey{opened.Name(), info.Size(), info.ModTime().UnixNano()}
	if known, found := sourceReads.Load(key); found {
		return known.(source), nil
	}
	var output bytes.Buffer
	command := exec.CommandContext(callContext, "ffprobe", "-v", "error", "-of", "json", "-show_entries",
		"format=format_name,start_time,duration:stream=index,codec_type,codec_name,codec_long_name,codec_tag_string,extradata_size,profile,width,height,pix_fmt,sample_rate,bit_rate,channels,bits_per_raw_sample,has_b_frames,color_transfer,start_time,avg_frame_rate,r_frame_rate:stream_disposition=default,attached_pic:stream_tags=language", input)
	command.ExtraFiles, command.Stdout = []*os.File{opened}, &output
	if runError := runFFmpeg(command); runError != nil {
		return source{}, runError
	}
	var probed struct {
		Format struct {
			Name            string  `json:"format_name"`
			Start           float64 `json:"start_time,string"`
			DurationSeconds float64 `json:"duration,string"`
		} `json:"format"`
		Streams []probedStream `json:"streams"`
	}
	if decodeError := json.Unmarshal(output.Bytes(), &probed); decodeError != nil {
		return source{}, fmt.Errorf("reading ffprobe: %w", decodeError)
	}
	read := source{durationSeconds: probed.Format.DurationSeconds}
	if probed.Format.Name != "matroska,webm" {
		read.durationSeconds += probed.Format.Start
	}
	for index, stream := range probed.Streams {
		switch {
		case read.video == nil && stream.Type == "video" && stream.Disposition.AttachedPic == 0:
			read.video = &probed.Streams[index]
		case stream.Type == "audio":
			read.tracks = append(read.tracks, stream)
		}
		if stream.BFrames > 0 && probed.Format.Name == "matroska,webm" {
			read.seekEarlySeconds = 3.0 / 23
		}
	}
	if len(read.tracks) > 0 {
		read.audio = &read.tracks[max(0, slices.IndexFunc(read.tracks, func(track probedStream) bool { return track.Disposition.Default == 1 }))]
	}
	sourceReads.Store(key, read)
	return read, nil
}

var errNoVideoStream = errors.New("it has no video")

func (probed source) cantPlay() string {
	switch {
	case probed.video == nil:
		return errNoVideoStream.Error()
	case probed.video.Codec == "h264" && !untouched(*probed.video):
		return "its video is H.264 " + probed.video.Profile
	case !untouched(*probed.video) && probed.video.Codec != "vp9":
		return "its video is " + probed.video.LongName
	}
	return ""
}

func probeSource(callContext context.Context, opened *os.File) (probe, error) {
	probed, failure := readSource(callContext, opened)
	if failure != nil {
		return probe{}, failure
	}
	answer := probe{DurationSeconds: probed.durationSeconds, CantPlay: probed.cantPlay()}
	if answer.CantPlay != "" {
		return answer, nil
	}
	answer.FrameRate = cmp.Or(fraction(probed.video.AvgFrameRate), fraction(probed.video.BaseFrameRate))
	for _, track := range probed.tracks {
		codec, _, _ := strings.Cut(track.Codec, "_")
		answer.AudioTracks = append(answer.AudioTracks, audioTrack{track.Tags.Language, cmp.Or(audioCodecs[track.Codec], strings.ToUpper(codec)), track.Channels, track.Index == probed.audio.Index})
	}
	untilMoovContext, stop := context.WithCancel(callContext)
	defer stop()
	start := &untilMoov{stop: stop}
	if streamError := streamSource(untilMoovContext, opened, probed, 0, start); streamError != nil {
		return probe{}, streamError
	}
	answer.Codecs, failure = codecs(start.header)
	return answer, failure
}

func streamSource(callContext context.Context, opened *os.File, probed source, from float64, writer io.Writer) error {
	arguments := []string{"-nostdin", "-v", "error"}
	// A second early: on an MP4, -ss picks the keyframe by decode time, which can show after from.
	if from > 1 {
		arguments = append(arguments, "-seek_timestamp", "1", "-ss", strconv.FormatFloat(from-1, 'f', -1, 64))
	}
	arguments = append(arguments, "-copyts", "-i", input, "-map", fmt.Sprint("0:", probed.video.Index), "-map_chapters", "-1")
	arguments = append(arguments, copyVideo(*probed.video)...)
	if probed.audio != nil {
		audio := momentAudio(*probed.audio)
		if probed.audio.Codec == "flac" && probed.audio.Bits > 16 {
			audio = []string{"-c:a", "flac", "-sample_fmt", "s16"}
		}
		arguments = append(append(arguments, "-map", fmt.Sprint("0:", probed.audio.Index)), audio...)
	}
	command := exec.CommandContext(callContext, "ffmpeg", append(arguments,
		"-avoid_negative_ts", "disabled", "-use_editlist", "0", "-movflags", "frag_keyframe+empty_moov+default_base_moof+frag_discont",
		"-frag_duration", "1000000", "-f", "mp4", "pipe:1")...)
	command.ExtraFiles, command.Stdout = []*os.File{opened}, writer
	if runError := runFFmpeg(command); runError != nil && callContext.Err() == nil {
		return runError
	}
	return nil
}

var hdrTransfers = map[string]bool{"smpte2084": true, "arib-std-b67": true}

func grabFrame(callContext context.Context, opened *os.File, at float64, width int) ([]byte, error) {
	probed, readError := readSource(callContext, opened)
	if readError != nil {
		return nil, readError
	}
	if probed.video == nil {
		return nil, errNoVideoStream
	}
	filters := fmt.Sprintf("scale=w='trunc(min(%d,iw*sar)/2)*2':h='trunc(ow/dar/2)*2'", width)
	if hdrTransfers[probed.video.Transfer] {
		filters += "," + toneMap(probed.video.Transfer)
	}
	var jpeg bytes.Buffer
	command := exec.CommandContext(callContext, "ffmpeg", "-nostdin", "-v", "error", "-thread_type", "slice",
		"-seek_timestamp", "1", "-ss", strconv.FormatFloat(at+probed.seekEarlySeconds, 'f', -1, 64), "-noaccurate_seek", "-i", input,
		"-map", fmt.Sprint("0:", probed.video.Index), "-frames:v", "1", "-fps_mode", "passthrough",
		"-vf", filters, "-q:v", "5", "-f", "image2pipe", "-c:v", "mjpeg", "pipe:1")
	command.ExtraFiles, command.Stdout = []*os.File{opened}, &jpeg
	if runError := runFFmpeg(command); runError != nil {
		return nil, runError
	}
	if jpeg.Len() == 0 {
		return nil, fmt.Errorf("FFmpeg found no frame at %v s", at)
	}
	return jpeg.Bytes(), nil
}

func sourceThumbnail(callContext context.Context, data string, opened *os.File, at float64) ([]byte, error) {
	info, failure := opened.Stat()
	if failure != nil {
		return nil, failure
	}
	// Named after the Source's path, size and modification time too, so a Source replaced in place gets thumbnails of its own.
	name := fmt.Sprintf("thumbnails/%x.jpg", sha256.Sum256(fmt.Appendf(nil, "%q %d %d %g", opened.Name(), info.Size(), info.ModTime().UnixNano(), at)))
	return cached(data, name, func() ([]byte, error) { return grabFrame(callContext, opened, at, 320) })
}

func toneMap(transfer string) string {
	return "setparams=color_primaries=bt2020:colorspace=bt2020nc:color_trc=" + transfer +
		",zscale=t=linear:npl=100,format=gbrpf32le,zscale=p=bt709,tonemap=hable:desat=0,zscale=t=bt709:m=bt709:r=tv,format=yuv420p"
}

type frames struct {
	Keyframes            []float64 `json:"keyframes"`
	CleanEnds            []float64 `json:"cleanEnds"`
	decodeStop, frameEnd float64
}

func framesAround(callContext context.Context, opened *os.File, at, to float64) (frames, error) {
	probed, failure := readSource(callContext, opened)
	if failure != nil {
		return frames{}, failure
	}
	if probed.video == nil {
		return frames{}, errNoVideoStream
	}
	read := max(at, probed.video.Start)
	var output bytes.Buffer
	command := exec.CommandContext(callContext, "ffprobe", "-v", "error", "-select_streams", fmt.Sprint(probed.video.Index),
		"-read_intervals", strconv.FormatFloat(read-1, 'f', -1, 64)+"%"+strconv.FormatFloat(max(read, to)+2, 'f', -1, 64),
		"-show_entries", "packet=pts_time,dts_time,flags", "-of", "csv=p=0", input)
	command.ExtraFiles, command.Stdout = []*os.File{opened}, &output
	if failure := runFFmpeg(command); failure != nil {
		return frames{}, failure
	}
	return framesIn(output.String(), at, to, untouched(*probed.video))
}

func framesIn(packets string, at, to float64, copied bool) (frames, error) {
	var decoded, decodedAt, keyframes []float64
	for line := range strings.FieldsSeq(packets) {
		pts, rest, _ := strings.Cut(line, ",")
		dts, flags, _ := strings.Cut(rest, ",")
		shownTime, failure := strconv.ParseFloat(pts, 64)
		key := strings.HasPrefix(flags, "K")
		if failure != nil || strings.Contains(flags, "D") || len(decoded) == 0 && !key {
			continue
		}
		decodedTime, failure := strconv.ParseFloat(dts, 64)
		if failure != nil {
			decodedTime = math.NaN()
		}
		decoded, decodedAt = append(decoded, shownTime), append(decodedAt, decodedTime)
		if key {
			keyframes = append(keyframes, shownTime)
		}
	}
	if len(keyframes) == 0 {
		return frames{}, fmt.Errorf("FFmpeg found no keyframe around %v s", at)
	}
	from := keyframes[0]
	for _, keyframe := range keyframes {
		if keyframe <= at {
			from = keyframe
		}
	}
	firstAfter := make([]float64, len(decoded))
	for i, first := len(decoded)-1, math.Inf(1); i >= 0; i-- {
		firstAfter[i], first = first, min(first, decoded[i])
	}
	found := frames{CleanEnds: []float64{}}
	if !copied {
		shownOrder := slices.Sorted(slices.Values(decoded))
		for index, shown := range shownOrder {
			if from <= shown && shown <= to {
				found.CleanEnds, found.decodeStop, found.frameEnd = append(found.CleanEnds, shown), math.Inf(1), math.Inf(1)
				if index+1 < len(shownOrder) {
					found.frameEnd = shownOrder[index+1]
				}
			}
		}
	} else {
		last := math.Inf(-1)
		for index, shown := range decoded {
			last = max(last, shown)
			if from <= last && last <= to && last < firstAfter[index] {
				stop := math.Inf(1)
				if index+1 < len(decoded) {
					stop = (decodedAt[index] + decodedAt[index+1]) / 2
				}
				found.CleanEnds, found.decodeStop, found.frameEnd = append(found.CleanEnds, last), stop, firstAfter[index]
			}
		}
	}
	found.Keyframes = slices.DeleteFunc(keyframes, func(keyframe float64) bool { return keyframe < from || keyframe > max(from, to) })
	return found, nil
}

func cutMoment(callContext context.Context, opened *os.File, probed source, origin moment, start, end float64, file string, progress func(percent int)) (keyframe, lastFrame float64, failure error) {
	if probed.video == nil {
		return 0, 0, errNoVideoStream
	}
	first, failure := framesAround(callContext, opened, start, start)
	if failure != nil {
		return 0, 0, failure
	}
	last, failure := framesAround(callContext, opened, end, end)
	if failure != nil {
		return 0, 0, failure
	}
	keyframe, lastIndex := first.Keyframes[0], len(last.CleanEnds)-1
	if lastIndex < 0 || last.CleanEnds[lastIndex] < keyframe {
		return 0, 0, fmt.Errorf("it has no frame from %v s through %v s", start, end)
	}
	lastFrame = last.CleanEnds[lastIndex]
	stop, frameEnd := last.decodeStop, last.frameEnd
	if math.IsNaN(stop) {
		return 0, 0, fmt.Errorf("FFmpeg can't tell when the frame at %v s is decoded", lastFrame)
	}
	if math.IsInf(frameEnd, 1) {
		frameEnd = lastFrame + probed.video.frameLengthSeconds()
	}
	seconds := func(at float64) string { return strconv.FormatFloat(at, 'f', -1, 64) }
	earlySeconds := probed.seekEarlySeconds + 0.001
	from := []string{"-seek_timestamp", "1", "-ss", seconds(keyframe + earlySeconds), "-itsoffset", seconds(earlySeconds)}
	arguments := slices.Concat([]string{"-nostdin", "-v", "error"}, from)
	if !untouched(*probed.video) {
		arguments = append([]string{"-vaapi_device", "/dev/dri/renderD128"}, append(arguments, "-noaccurate_seek")...)
	}
	if !math.IsInf(stop, 1) {
		arguments = append(arguments, "-t", seconds(stop-keyframe))
	}
	arguments = append(arguments, "-i", input)
	streams := slices.Concat([]string{"-map", fmt.Sprint("0:", probed.video.Index), "-map_chapters", "-1"}, momentVideo(*probed.video))
	tags := []string{"-map_metadata", "-1", "-metadata", "creation_time=" + origin.Created.UTC().Format("2006-01-02T15:04:05.000000Z07:00"),
		"-metadata", "moments.source_name=" + origin.SourceName, "-metadata", "moments.source_path=" + origin.SourcePath, "-metadata", "moments.start=" + seconds(origin.Start+keyframe)}
	if probed.audio != nil {
		arguments = slices.Concat(arguments, from, []string{"-i", input})
		streams = slices.Concat(streams, []string{"-map", fmt.Sprint("1:", probed.audio.Index)}, momentAudio(*probed.audio))
		if origin.AudioTrack != nil {
			tags = append(tags, "-metadata", "moments.audio_track="+strconv.Itoa(*origin.AudioTrack))
		}
		if probed.audio.Tags.Language != "" {
			tags = append(tags, "-metadata:s:a:0", "language="+probed.audio.Tags.Language)
		}
	}
	// ponytail: a Moment through the Source's last frame has no end tag when ffprobe can't tell the frame rate; the Source's duration if one turns up.
	if !math.IsInf(frameEnd, 1) {
		streams = append(streams, "-t", seconds(frameEnd-keyframe))
		tags = append(tags, "-metadata", "moments.end="+seconds(origin.Start+frameEnd))
	}
	command := exec.CommandContext(callContext, "ffmpeg", slices.Concat(arguments, streams, tags, []string{"-write_tmcd", "0", "-strict", "unofficial", "-movflags", "+faststart+use_metadata_tags",
		"-progress", "pipe:1", "-stats_period", "0.1", "-f", "mp4", "-y", "file:" + file})...)
	lengthSeconds := frameEnd - keyframe
	if math.IsInf(lengthSeconds, 1) {
		lengthSeconds = lastFrame - keyframe
	}
	command.ExtraFiles, command.Stdout = []*os.File{opened}, &progressLines{lengthSeconds: lengthSeconds, report: progress}
	if failure := runFFmpeg(command); failure != nil {
		return 0, 0, failure
	}
	if probed.audio != nil && probed.audio.Codec == "flac" {
		return keyframe, lastFrame, unknownFLACFrameSizes(file)
	}
	return keyframe, lastFrame, nil
}

type progressLines struct {
	lengthSeconds float64
	report        func(percent int)
	partialLine   []byte
}

func (lines *progressLines) Write(chunk []byte) (int, error) {
	lines.partialLine = append(lines.partialLine, chunk...)
	for {
		line, rest, whole := bytes.Cut(lines.partialLine, []byte("\n"))
		if !whole {
			return len(chunk), nil
		}
		lines.partialLine = rest
		written, isTime := bytes.CutPrefix(line, []byte("out_time_us="))
		if microseconds, parseError := strconv.ParseFloat(string(written), 64); isTime && parseError == nil && lines.lengthSeconds > 0 {
			lines.report(int(min(max(microseconds/1e6/lines.lengthSeconds, 0), 1) * 100))
		}
	}
}

func checkMoment(callContext context.Context, file string, lastFrame, frameLengthSeconds float64) error {
	var output bytes.Buffer
	command := exec.CommandContext(callContext, "ffprobe", "-v", "error", "-select_streams", "V:0",
		"-show_entries", "packet=pts_time,flags", "-of", "csv=p=0", "file:"+file)
	command.Stdout = &output
	if runError := runFFmpeg(command); runError != nil {
		return runError
	}
	packets := strings.Fields(output.String())
	if len(packets) == 0 {
		return errNoVideoStream
	}
	lastShown := math.Inf(-1)
	for index, packet := range packets {
		pts, flags, _ := strings.Cut(packet, ",")
		shownTime, parseError := strconv.ParseFloat(pts, 64)
		if index == 0 && !strings.HasPrefix(flags, "K") {
			return errors.New("starts on a frame that isn't a keyframe")
		}
		if index == 0 && (parseError != nil || math.Abs(shownTime) > 0.001) {
			return fmt.Errorf("starts at %s s, not 0", pts)
		}
		if parseError == nil && !strings.Contains(flags, "D") {
			lastShown = max(lastShown, shownTime)
		}
	}
	framesOff := int(math.Round((lastShown - lastFrame) / frameLengthSeconds))
	noun := "frames"
	if framesOff == 1 || framesOff == -1 {
		noun = "frame"
	}
	switch {
	case framesOff > 0:
		return fmt.Errorf("ends %d %s after the mark", framesOff, noun)
	case framesOff < 0:
		return fmt.Errorf("ends %d %s before the mark", -framesOff, noun)
	}
	return nil
}

func fraction(text string) float64 {
	var numerator, denominator float64
	if _, scanError := fmt.Sscanf(text, "%g/%g", &numerator, &denominator); scanError != nil || denominator == 0 {
		return 0
	}
	return numerator / denominator
}

func runFFmpeg(command *exec.Cmd) error {
	var stderr bytes.Buffer
	command.Stderr = &stderr
	if runError := command.Run(); runError != nil {
		return fmt.Errorf("%s: %w:\n%s", command.Args[0], runError, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func lastLine(failure error) string {
	lines := strings.Split(strings.TrimSpace(failure.Error()), "\n")
	return lines[len(lines)-1]
}
