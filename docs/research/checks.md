# What the checks outside CI rely on

**In brief.** The checks in `web/checks/` run on the Mac, outside CI, in the system WebKit
and in headless Chrome at once, both muted. Six of the eight run through a host run: this
branch's server on the Umbrel, against the real Home mounted read-only. Two of those, the
Trimmer check and the Moments check, play every Source of the test set. They hold only
under conditions the code cannot show: WebKit's window stays visible, sound is muted by
the view and not by the page, and the test set's paths never reach the repo. Read this
before changing `runPage` in `web/checks/harness.mjs`, `web/checks/wkrun.swift` or
`umbrel/host-run.sh`, before adding a check, and before pasting a check's output into a
pull request.

Describes the checks at commit `8a6a7a3` (2026-11-27). The findings were comments in
`web/checks/` and `umbrel/host-run.sh`; a number such as #22 is the issue one came from.
What the harness and the host run do was checked against the code. What WebKit, Chrome or
iOS does is recorded from the comments unless a check is named. `CLAUDE.md` has each
check's command, and `docs/agents/workflow.md`, under *The Umbrel*, where an agent may
write there. The player's findings are in [trimmer-playback.md](trimmer-playback.md), a
hidden page's in [background-play.md](background-play.md).

## What each check needs

| Check | Needs |
|---|---|
| Codec (`codec.mjs`), share page (`share.mjs`) | The harness, and videos FFmpeg makes in Docker. The share page check serves the Worker's own fetch handler over a bucket in memory. |
| Trimmer (`trimmer.mjs`), Moments (`moments.mjs`) | The harness, a host run, and every Source of the test set. |
| Play (`plays.mjs`), re-trim (`retrim.mjs`), background (`background.mjs`) | The harness, a host run, and Moments they save from the run's VP9 stand-in. |
| Trimmer's screen (`trimmer-screen.mjs`) | The harness, a host run, and the run's VP9 stand-in, which it opens in the Trimmer's screen and saves a Moment from (#241). |
| Share (`umbrel/host-run.sh share`) | A host run with the bucket credential, and two Sources of the test set. |
| iPhone (`umbrel/host-run.sh iphone`) | A host run, and the owner's iPhone on the LAN. |

## The harness

`runPage` opens one check page in both engines at once, and gives what each page posted.

- **On the Mac it needs no packages (#16).** A Swift program drives WebKit, built with
  `swiftc` on each run, and Node's own `WebSocket` drives Chrome, which must be installed.
  `makeMedia` needs Docker.
- **What it serves.** The files of `web/checks/`; a folder of media under `/media/`; the
  UI's modules under `/src/`, as JavaScript with their types stripped, so a check page
  runs the UI's own code. `serveModule` silences Node's warning that stripping types is
  experimental. Any other path goes on to the Moments server, or to a function such as
  the Worker's fetch handler, whose headers all reach the engine. From a server only the
  type, range and length headers do.
- **Single-range requests.** `serve` answers them, which WebKit needs to play media.
- **The answer is passed on as it streams.** A page that reads slowly holds the server
  back, and one that closes closes it.
- **Results.** A page posts `{ results }` or `{ error }` to `/results` within a limit,
  60 s unless the check gives another. Engines still open when the check exits are killed
  with it.
- **An error ends the check with its message**, rather than leaving it to time out. Each
  check page carries a first, plain `<script>` that posts an uncaught error or rejection
  as `{ error }`, ahead of the page's module, so a syntax error in the module ends the
  check too. `web/checks/share.js` catches and posts instead. A new check page needs the
  same script.
- **Commands on the Umbrel.** The six checks that take a host run also run commands
  there through `onUmbrel`. They read the test set's list, run ffprobe on a Source or a
  Moment, and remove their own Moments from the run's scratch folder. The re-trim check
  moves the VP9 stand-in aside and back, and the Play check reads the run's log of Plays.
- **Hiding and tapping.** A page hides and shows itself with `setHidden`, and taps an
  element, with the gesture sound needs, with `tap` and the element's selector: through
  `window.webkit.messageHandlers` in WebKit, through `window.setHidden` and `window.tap`
  in Chrome. With `tap` in the page's query, sound needs a gesture in both engines and
  WebKit's view stays muted.
- **A script at the start of each document**, when the check gives one, unbound by the
  page's Content Security Policy: the share page check's scenario runs that way. In
  WebKit it runs in the main frame only.
- **Media** comes from `makeMedia`: CI's image and FFmpeg 7.1.5 in Docker, on amd64 like
  CI and the Umbrel, made once for each script.
- **What shows a video decoded**, once its clock moves (`evidence` in `codec.html`): for
  video, a frame with real pixels, 16 colours of FFmpeg's test pattern where a flat or
  empty frame has 1. For audio, decoded bytes where the engine counts them (Chrome), else
  an audio track (WebKit). The Moments check asks 2 colours of a real Source, and starts
  its Moment 45% in, past any opening's dark frames. Between videos `codec.html` removes
  the `src` and calls `load()`, which frees the decoder for the next.

Relied on by: `runPage`, `serve`, `proxy`, `serveModule`, `makeMedia`, `onUmbrel`.

## WebKit under the harness

`inWebKit` builds `wkrun.swift` and runs it: the system WebKit, Safari's engine, in a
small window, until killed or its seconds pass.

- **It never takes focus.** Its activation policy is `.prohibited`; `.accessory` does take
  focus.
- **The window floats, to stay visible.** WebKit throttles hidden pages.
- **A hidden window ends the run** with the reason, exit code 2. Under a locked or
  sleeping screen, say, the page would be throttled until it times out.
- **The view mutes, not the page**, for sound and for taps' sound: WebKit suspends silent
  playback once hidden. With `sound` or `tap` in the page's query the runner mutes the
  view with `_setPageMuted:`, and exits with code 3 if the view did not mute, so no sound
  reaches the speakers.
- **Sound needs a gesture** unless the page's query has `sound`.
- **No Picture in Picture.** The share page check expects no button for it in WebKit, and
  one in Chrome.

Relied on by: `inWebKit`, `endIfHidden`, and every check.

## Chrome under the harness

`inChrome` runs headless Chrome with `--mute-audio` and a profile of its own, and drives
it over its DevTools socket.

- **Its log is what the page logged.** What Chrome itself prints is noise.
- **Hidden means another tab.** `setHidden` opens a second tab and activates it, and
  activates the page's tab to show it again.
- **A tap is a click with `userGesture`.**
- **Unmuted without a tap only at volume 0.** WebKit would suspend that once hidden, so
  its runner mutes the view instead. The background check sets the volume in Chrome alone.

Relied on by: `inChrome`, `web/checks/background.html`.

## The host run

`umbrel/host-run.sh start` builds this branch's server, runs it on the Umbrel host against
the real Home, and prints a localhost URL that reaches it from the Mac through a tunnel
(#22). Each branch gets its own run, port and scratch folder; the port is the first free
one, found under a lock held until the server listens on it.

- **A run is named after its branch**, and the name makes its scratch folder's path.
  `scratch_of` takes letters, digits, `-` and `_` only, before anything there is written
  or removed: a branch named with a `/` gets no run.
- **Read-only, but for scratch.** In an unprivileged user namespace, all of the Umbrel
  user's home folder is mounted read-only, Home and the app hooks umbreld runs as root
  included. On top sit scratch folders where Moments writes: the Moments folder, MeTube's
  downloads, and app data, which holds uploads. So nothing a run does can reach a real
  Source.
- **As in the container.** The server runs from `/`, as uid 1000, without the rights to
  change the mounts. It is the first process of its own PID namespace, so what it starts
  ends with it.
- **A known limit.** The same disk stays writable through two other mount points, which no
  path from Home or app data leads to. Every mount would need to be read-only if a run
  ever needs more.
- **It serves only when the mounts are right.** `serve` waits for `GET /api/mounts`, as
  CI's image check does, and stops the server unless Home is read-only and the two
  folders are writable.
- **It ends as umbrelOS stops a container**: SIGTERM, then SIGKILL after 10 s.
  `restart` ends the server and starts it again on the same folders and port.
- **The GPU's driver** is the image's version, fetched once and checked by its checksum,
  since the server runs outside the image. It changes with the `Dockerfile`.

Relied on by: `serve`, `end_program`, `fetch_va_driver`, `scratch_of`.

## The test set

About ten real Sources, one to a line in a file kept on the Umbrel: a path in Home, a tab,
and the traits the Source covers (#22). The paths stay out of the repo. `start` reports a
Source gone missing, to be replaced by one with the same traits.

**A pass prints traits and codec strings only, so it can go into a pull request. A failure
may print paths: read it before pasting it anywhere. `start` names a missing Source by its
path, so its output is read before it is pasted too.**

The traits the set covers together, and what each is there for, read from the checks and
the other notes:

| Trait | What it is there to catch |
|---|---|
| Matroska and MP4 | FFmpeg and ffprobe seek each differently ([seeking-and-cutting.md](seeking-and-cutting.md)). |
| HEVC tagged `hev1` | The stream keeps `hev1`, a Moment must be `hvc1` ([mp4-and-codecs.md](mp4-and-codecs.md)). The Moments check fails a Moment whose HEVC is `hev1`. |
| H.264 High 10 | Plays untouched by #13's table, and the GPU can't decode it ([frames-hdr-and-gpu.md](frames-hdr-and-gpu.md)). |
| Dolby Vision 8.1 | The Moments check fails a Moment that lost its Dolby Vision 8 configuration. |
| DTS and TrueHD | Audio that doesn't play untouched: converted to AAC as the stream runs. |
| Several audio tracks | A stream carries one: the default, else the first. |
| 11 s keyframe gaps | The longest GOP a seek decodes whole, and the gap a start's nudge reaches past (#14). |
| x265 open GOP | Keyframes with leading frames, where a seek by decode time lands late (#11). |
| 4K SDR, 4K HDR10 | The share check picks one Source by each, and holds its Share copy to H.264 High, 8-bit, 1080p at most, without an HDR transfer. |
| H.264 with AAC | The Sources the Trimmer check times (#23, #24). |
| VP9, AV1 | Two MeTube downloads that each run makes with FFmpeg, until the owner downloads real ones. The Trimmer copies VP9 and a Save converts it; AV1 plays untouched. |

The two stand-ins are 90 s of FFmpeg's test pattern, with a keyframe every 5 s as
YouTube's have. That is longer than the 30 s the Trimmer streams ahead, so the Trimmer
check's seeks to 60% and to 30% can need streams of their own. A run's MeTube folder is
scratch, so real MeTube downloads in the set are copied into it.

## The Trimmer check

Through a host run, the Trimmer's player plays every Source of the test set in both
engines, muted (#23, #24, #25, #30). For each Source:

1. **10 s from its start.** Every frame shows at one of the Source's own packet times, the
   first frame first. The tolerance is 2 µs: ffprobe writes microseconds, and Chrome keeps
   them.
2. **Seeks, paused.** Inside the buffer, a frame on, a frame back, to 60%, back to 30%,
   and two at once. Each lands on the frame it aims at, with a new stream exactly when its
   time was outside the buffer.
3. **8 s at 2×**, the Trimmer's fastest: within 10% of twice the speed, with no stall.
   That runs past what the stream held when it began, so the stream has to keep up. A
   stall is a wait once frames have begun to show: a wait before the first frame is none,
   since the last seek's stream may still be filling when the 2× begins.
4. **A loop** of 3 s, 45 s in, marked as I and O would mark it: 5 passes, no frame outside
   the marks, each pass from the start's frame. How long the last frame holds is reported.
5. **Times.** On H.264 with AAC the first frame shows within a second, as the stream's 1 s
   fragments allow, and a seek's frame within a second. The rest are mostly 4K, whose
   times hang on how fast the tunnel carries a stream, so theirs are only reported.

After each pause the page waits 300 ms before it counts frames again, for frames already
on their way.

## On the iPhone

In `umbrel/iphone/index.html`, nothing awaits before the first `play()`, so the tap that
starts the run lets the video play. Its `<video>` stays fixed in a corner of the screen
for the reason in [background-play.md](background-play.md).
