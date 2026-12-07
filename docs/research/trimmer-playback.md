# How the Trimmer plays a Source through MediaSource

**In brief.** The Trimmer's player feeds one SourceBuffer with the server's live stream of
a Source, and a seek outside the buffer replaces that stream: remove, abort, fetch from
the new time, and set `currentTime` only once the buffer holds the frame. Three rules keep
it frame-exact in WebKit and Chrome: the frame clock is `mediaTime`, a seek aims at a
frame's middle, and a loop goes back to a millisecond into its start's frame. The server
does its part: the stream starts a second early, for an MP4's seek and for WebKit, and for
WebKit alone its FLAC is 16-bit and `Opus` and `fLaC` keep their case. Read this before
changing `playSource` in `web/src/player.ts`, or `streamSource` and `codecs` in
`media.go`.

Describes the player and the server at commit `8a6a7a3` (2026-11-27), in WebKit and Chrome
on the Mac. The findings were comments in `web/src/player.ts`, `media.go`, `media_test.go`
and `web/checks/trimmer.mjs`; a number such as #11 is the issue one came from. What the
player and the server do was checked against the code. What WebKit or Chrome does is
recorded from the comments, which name no browser version, unless a check or a test is
named. Where the stream starts and what it carries are in
[seeking-and-cutting.md](seeking-and-cutting.md) and
[mp4-and-codecs.md](mp4-and-codecs.md); the Trimmer check is in [checks.md](checks.md).
Issue #11's own research note has this file's name on the `research/trimmer-playback`
branch, which is never merged: its measurements are there and on #11.

## Words

| Word | Meaning here |
|---|---|
| MediaSource, SourceBuffer | The browser's API for video a page feeds piece by piece. The page appends the stream's bytes to a SourceBuffer, and the `<video>` plays what it holds. |
| The buffer | The stretches of time the SourceBuffer holds: `video.buffered`. |
| The frame clock | `requestVideoFrameCallback`, which tells the page each frame as it shows. Its `mediaTime` is the frame's own time. |
| Aim | The time the player takes as its playhead: the middle of the frame on screen, or where a seek is on its way to. |

## Opening a Source

`playSource` makes a MediaSource, gives it to the `<video>`, and asks for the Source's
probe (`GET /api/source`). It imports nothing, so `web/checks/trimmer.html` loads the file
by itself, its types stripped by the harness and nothing bundled, and the Trimmer check
runs the player the Trimmer runs. `web/src/Retrim.tsx` plays through `playSource`, `loop`
and `hold` too.

- **`play()` at once.** It is called while the owner's click still counts, so Safari lets
  the Source play with sound. Otherwise it waits for Space.
- **One SourceBuffer**, added with the probe's codec strings. Every stream goes to it.
- **The duration is set once, before any seek (#11).** Issue #11 records why: otherwise a
  seek past the buffered end clamps there, and playback stalls.
- **A stream can change the type.** Each stream's `Content-Type` gives its own codec
  strings, since a stream of another audio track can carry another codec. When they
  differ from the buffer's, `streamFrom` calls `changeType`. `switchAudio` starts the
  stream of another audio track, from the frame on screen.
- **30 s ahead of the playhead at most** (`AHEAD_SECONDS`). Past it the player stops
  reading, so the stream waits, and so does its FFmpeg on the Umbrel.
- **No room left.** When the browser refuses a chunk with `QuotaExceededError`, `append`
  waits for the playhead to move on, which frees what is behind it, and tries again.
- **Stopping.** `stop` removes the `<video>`'s `src` and calls `load()`, which detaches
  the MediaSource.

Relied on by: `playSource`, `streamFrom`, `append`, `switchAudio`, `stop`; `typedStream`
in `main.go` sets each stream's `Content-Type`.

## Replacing the buffer

`seek` sets `currentTime` when the buffer holds the time. Otherwise, or while a stream is
still being replaced, it calls `streamFrom`, which puts the server's stream from that time
in the buffer in place of the one there (#11).

- **One at a time.** The old stream's fetch is aborted, and the new stream waits until the
  old one has let go of the buffer. A stream replaced before it began fetches nothing, so
  two seeks at once start one stream.
- **`remove()`, then `abort()`.** `remove()` empties the buffer, and leaves the
  MediaSource open again if the old stream had ended it. Once it is done, `abort()` drops
  the half-read fragment.
- **By `updating`, not by one `updateend`.** An `updateend` can be an earlier operation's,
  come late. So `settled` waits until the buffer is not updating.
- **`currentTime` only once the buffer holds the frame.** WebKit can end a seek that is
  still waiting for its frame on the next keyframe. So `arrive` runs after each chunk, and
  seeks the `<video>` when the buffer holds the time.
- **No earlier than the buffer's start.** The first frame isn't always at 0, and WebKit
  plays only from where every track has started (#11). `arrive` goes to half a frame past
  the buffer's start when the time asked is before it.
- **A time past the last frame never arrives.** When the stream ends first, `arrive` goes
  to the last frame.

Relied on by: `seek`, `streamFrom`, `arrive`, `settled`. The Trimmer check pins that a
seek starts a stream exactly when its time was outside the buffer (#24). It asks the page
whether the buffer held the time, and does not count 30 s: on a fast tunnel, WebKit can
hold more than the 30 s the player streams ahead, since its `buffered` lags.

## What the server does for WebKit

- **The stream starts a second early, for two reasons (#11).** On an MP4, `-ss` picks the
  keyframe by its decode time, which can come after the time asked, so the stream could
  begin after it. And WebKit plays a time only once every track has started there. So for
  a time over 1 s `streamSource` seeks a second before it. The Trimmer check covers it,
  outside CI, and no Go test does.
- **FLAC deeper than 16 bits becomes 16-bit FLAC.** WebKit's MediaSource stalls on it,
  though it plays as a file (#11). It is one of the rows where the stream is not what a
  Save writes, against ADR-0003's wording ([mp4-and-codecs.md](mp4-and-codecs.md)).
- **`Opus` and `fLaC` are written in that case** in the codec strings `codecs` gives, or
  WebKit refuses them (#11). `TestProbeTellsHowTheTrimmerOpensASource` pins the strings.

Relied on by: `streamSource`, `codecs`.

## The frame clock and where a seek aims

- **The clock is `mediaTime`**, the frame's own time, never a count of callbacks: WebKit
  sometimes skips callbacks (#11).
- **A seek aims at a frame's middle.** Aimed at a frame's own time, Chrome can show the
  frame before (#11). So on each frame, unless a seek is under way, the player sets `aim`
  to `mediaTime` plus half a frame, and jumps and steps go from `aim`: they land as far
  into a frame as it is.
- **The last frame's middle at most**, which the buffer can hold.

Relied on by: the frame callback in `playSource`, `seek`, and the `jump`, `step` and
`playhead` it returns. The Trimmer check pins both in WebKit and in Chrome: every frame of
a Source's first 10 s shows at one of the Source's own packet times, and each seek, aimed
midway between a frame and the next, shows that frame.

## Loops and holds

`loop` plays the frames between two marks over and over. `loopBack` runs as each frame
shows, and seeks back when the frame aimed at is outside the loop or is its last.

- **Back once the last frame shows.** That keeps every other frame off screen, though
  WebKit holds the last one about a quarter second (#11).
- **To a millisecond into the start's frame**, not its middle. The start is a keyframe, as
  the marks put it, and its middle leaves it half its time: Chrome skips it when a refresh
  comes late.
- **The stream stops at the loop's end.** While a stretch loops and the buffer holds its
  end, the player reads no further, so the browser keeps the loop's start rather than
  freeing it for what comes after.
- **A hold** pauses on a frame while a mark moves. If the player was playing, it plays
  again 700 ms after the last hold (`HOLD_MS`), from a millisecond into the frame it is
  given.
- **A play paused at once doesn't count.** The `play` listener returns when the `<video>`
  is paused again by then.

Relied on by: `loop`, `hold`, `loopBack`, `streamFrom`. The Trimmer check pins the loop in
both engines (#30): over 5 passes no frame outside the marks shows, and each pass begins
on the start's frame. How long the last frame held is reported, not judged.
