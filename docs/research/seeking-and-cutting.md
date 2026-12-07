# Seeking and cutting a Source with FFmpeg and ffprobe

**In brief.** A Moment starts on a keyframe and ends on a clean end: a copy of video can
begin only where decoding can, and can stop only where no frame still to come shows
earlier. Neither FFmpeg nor ffprobe seeks to exactly the time asked for: in Matroska with
B-frames FFmpeg's `-ss` lands 3/23 s early, and in MP4 both seek by decode time, which
lands late on a keyframe with leading frames. So the server aims each seek (later by
`seekEarly`, or a second early), reads only the packets around a time, and ends a copy
with two limits, one by decode time on the video and one by the frames' own time on the
output. Read this before changing `readSource`, `framesAround`, `cutMoment`,
`streamSource` or `grabFrame`.

Describes FFmpeg and ffprobe 7.1.5 and the server at commit `8a6a7a3` (2026-11-27). The
findings were comments in `media.go`, its tests, `web/src/marks.ts` and
`web/checks/trimmer.mjs`; a number such as #11 is the issue one came from. What the server
does was checked against the code. What FFmpeg, ffprobe or a browser does, and every
measurement, is recorded from the comments unless a test is named. The MP4s the server
writes are in [mp4-and-codecs.md](mp4-and-codecs.md), stills in
[frames-hdr-and-gpu.md](frames-hdr-and-gpu.md).

## Words

| Word | Meaning here |
|---|---|
| The Source's own time | The times the Source's file gives its frames, in seconds. They need not start at 0: a Matroska Source can start 10 s in, as some remuxes do. |
| Packet | One coded frame, as the file holds it. ffprobe lists packets in decode order. |
| Own time, decode time | When a frame shows (ffprobe's `pts_time`), and when it is decoded (`dts_time`). |
| Keyframe | A frame that decodes without any other: ffprobe's flag `K`. |
| B-frames | Frames decoded after a frame they show before. With them, frames show out of their decode order, the video's decode times start before its first frame's own time, and a keyframe's decode time comes before its own time. |
| GOP, leading frames | A GOP is a keyframe and the frames up to the next keyframe. Leading frames are decoded after a keyframe but shown before it: x265's open GOP gives its keyframes some. |
| Edit list | What tells which stretch of an MP4 track shows. |
| Copy, convert | A copy takes a stream's packets as they are (`-c copy`). Converting decodes them and encodes them again. |

## What ffprobe tells of a Source

- **Asked once.** `readSource` keeps what ffprobe read in `sourceReads`, by the Source's
  path, size and modification time, so a Source replaced in place is read again. The
  Trimmer starts one stream for each seek, and each would otherwise ask again: 0.1 to
  0.25 s on the Umbrel.
- **Duration.** ffprobe counts a Matroska Source's duration from 0, as its own time runs,
  and any other's from its start. So `readSource` adds the format's `start_time` unless
  the format is `matroska,webm`, and `duration` is where the Source ends in its own time.
- **Frame rate.** ffprobe gives frames a second as fractions such as `24000/1001`: the
  average (`avg_frame_rate`), and the base rate (`r_frame_rate`) for when it can't tell
  the average. A rate it can't tell comes as `0/0`, which `fraction` reads as 0, for
  none. `frameLength` and `probeSource` take the average, or else the base rate.

Relied on by: `readSource`, `frameLength`, `probeSource`.

## Where FFmpeg's `-ss` lands

`-ss` before an input seeks to a keyframe. How far that keyframe is from the time asked
depends on the container:

| Container | Where `-ss` lands | The server's answer |
|---|---|---|
| Matroska and WebM with B-frames | 3/23 s earlier than its time (#4; the figure is in FFmpeg's `ffmpeg_demux.c`) | `readSource` sets `seekEarly` to 3/23 s when the format is `matroska,webm` and a stream's `has_b_frames`, how many frames B-frames hold back, is above 0. Aimed that much later, a seek lands on the keyframe at or before its time. |
| MP4 | By decode time, shifted by the video's first delay. That is exact, but for keyframes with leading frames: a time up to a few frames before one lands on it (#11) | `seekEarly` stays 0. Where landing late matters, `streamSource` and `framesAround` start a second early. `grabFrame` does not, so its still can be that later keyframe. |

`-seek_timestamp 1` puts `-ss` in the Source's own time, rather than counting from the
Source's start. Every `-ss` the server passes comes with it.

Relied on by: `readSource`, `grabFrame`, `cutMoment`, and `streamSource` when it seeks,
which is when `from` is over 1 s. `TestThumbnailIsTheKeyframeAtOrBeforeTheTime` pins
`seekEarly`.

## Where ffprobe's `-read_intervals` lands

`framesAround` reads a stretch of the video's packets with one ffprobe.

- **The start.** ffprobe starts on the keyframe at or before the interval's start, but on
  an MP4 by decode time, which lands a few frames late on a keyframe with leading frames
  (#11). So the interval starts a second early.
- **The end.** An end given as an offset (`%+`) counts from the keyframe ffprobe starts
  at. So `framesAround` gives the end as a time, as the Trimmer check
  (`web/checks/trimmer.mjs`) does for the packets around its seeks at 60% and at 30% of a
  Source.
- **How far.** An index of the whole Source takes a minute (#11), so ffprobe reads from a
  second before the time `at` to 2 s past the time `to`. Frames show at most half a second
  out of decode order (#10), so 2 s past `to` tells which frames up to `to` are clean
  ends.
- **Before the video.** A video can start seconds after its audio, 3 s in the test.
  Nothing is read before it.

Relied on by: `framesAround`, and through it `cutMoment`, `sourceStillThere` (in
`retrim.go`) and the route `GET /api/source/frames`.
`TestFramesAroundATimeAreWhereAMomentCanStartAndEnd` pins it.

## Where a Moment can start: keyframes

A Moment starts on a keyframe (#14). `framesAround` lists the keyframes from the one at or
before `at`, or else the Source's first, through `to`, and `cutMoment` starts on the first
listed for the start marked.

An MP4 cut mid-GOP by a stream copy has its edit list start after a keyframe. ffprobe
flags the packets before that start `D`: they never show, and nothing a Moment starts on
comes before them. `framesAround` leaves out every packet flagged `D` or with no time of
its own, which shows at no time, and every packet before the first keyframe it keeps,
which can't be decoded. So the earliest start is the first keyframe that shows.
`checkMoment` leaves `D` packets out of a Moment's last frame too.

Keyframes are 10 s apart in most Sources in Home, where the next one is up to 11 s on
(#14). x264's and x265's longest gap is 10.4 s, and web downloads have them 2 s apart. So
in `web/src/marks.ts` a nudge asks for frames `AHEAD_SECONDS` of the edge: 12 s for the
start, past a far nudge's 10 s (`FAR_SECONDS.start`) and past the next keyframe, and 2 s
for the end, past a far nudge's 1 s (`FAR_SECONDS.end`) and past the next clean end.
Before a gap between keyframes longer than those 12 s, a nudge on leaves the start where
it is, as on the Source's last keyframe; `AHEAD_SECONDS.start` is to be widened if a
Source has such a gap.

Relied on by: `framesAround`, `cutMoment`, `checkMoment`; `press`, `setAt`, `span` and
`nudge` in `web/src/marks.ts`.

## Where a Moment can end: clean ends

A **clean end** is a frame a Moment can end on. This is the term's one definition, and
`framesAround` holds its rule:

- **Video a Moment copies**, which is video that plays untouched (see
  [mp4-and-codecs.md](mp4-and-codecs.md)). Take the packets in decode order. A frame is a
  clean end when, at some packet, it is the frame that shows last of all those decoded so
  far, and every frame decoded after shows later than it. A copy that stops after that
  packet holds every frame that shows up to the clean end, and none that shows after it.
- **Video a Moment converts**, such as VP9 or H.264 4:2:2. Every frame is a clean end,
  with B-frames or without.

Without B-frames, frames are decoded in the order they show, so the rule makes every frame
a clean end (#10). The tests' AV1 has no B-frames. With B-frames only some frames are
clean ends: 1 to 11 frames apart at 24 fps in the movie of `web/src/marks.test.ts`.

The comments worded the term three ways: twice as "a frame a copy can end on", which
leaves out video a Moment converts, and once as the rule above, which is the code's.

For the latest clean end it lists, `framesAround` keeps two times that `cutMoment` cuts
by. `decodeStop` is a decode time between the last packet the copy takes and the next one,
their midpoint. `frameEnd` is when the clean end's frame stops showing: the next frame's
own time. Both are infinite where the Source ends, and `cutMoment` then takes the Source's
last frame as one frame long. No copy ends by a packet ffprobe gives no decode time: when
the last packet taken or the next one has none, `cutMoment` fails the Save, saying FFmpeg
can't tell when the frame is decoded.

Relied on by: `framesAround`, `cutMoment`; `press`, `setAt` and `nudge` in
`web/src/marks.ts`, which put an end on a clean end from the server's list. The tests read
the rule their own way, in `cleanEnds` in `media_test.go`.

## How a Save cuts

`cutMoment` runs FFmpeg once, with the same file as two FFmpeg inputs, one for the video
and one for the audio.

- **Each input starts on the keyframe (#4).** `-ss` is aimed a millisecond into the
  keyframe's frame, and `seekEarly` later than that. `-itsoffset` by the same amount
  undoes the aim, so the keyframe lands at 0 in the Moment.
- **Copied video stops by decode time.** An input's `-t` counts by decode time, which
  B-frames put before a frame's own time. The video input's `-t` runs to `decodeStop`, so
  the video is read up to the first packet decoded after the end's frame.
- **The sound stops by its own time (#10).** The output's `-t` runs to `frameEnd`, and
  stops the sound at the first audio frame after the end's frame. One `-t` for both would
  stop the sound early, by as much as decode time runs ahead.
- **Video a Moment converts** is decoded from the keyframe itself. Its input gets
  `-noaccurate_seek`, since an accurate seek to just past the keyframe would drop it. Its
  `decodeStop` is always infinite, so its input gets no `-t`, and the output's `-t` ends
  the video as it ends the sound.

Relied on by: `cutMoment`, and `checkMoment`, which reads the Moment back: a keyframe at 0
first, and the clean end as the last frame it shows. `TestSaveCutsTheMarkedMoment` pins
it.

## How the Trimmer's stream starts

`streamSource` writes a stream so that the time `from` plays. When `from` is over 1 s it
seeks with `-ss` a second before `from`, so the stream starts from a keyframe a second or
more early (#11). On an MP4, `-ss` picks the keyframe by its decode time, which can come
after `from`. And WebKit plays a time only once every track has started there.

The seek that shows it is to the last frame before a keyframe. It decodes a whole GOP, and
a stream for it lands late unless it starts early enough (#11). The Trimmer check aims its
seeks there: for each time, the last frame before the first keyframe at least a second
later.

Relied on by: `streamSource`. The Trimmer check covers it, outside CI. No Go test does:
`TestStreamFromATimeHoldsThatTimesFrameAndSound` passes with `-ss` at `from` too.
