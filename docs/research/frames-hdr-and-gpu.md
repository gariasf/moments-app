# Stills, tone mapping and the Umbrel's GPU

**In brief.** Every still the server makes, a Trimmer thumbnail, a Moment's poster or a
Share copy's poster, is a keyframe, because a keyframe decodes alone in a fraction of a
second where decoding up to the exact frame could take 6 s. It is the keyframe at or
before the time asked for, with one exception: on an MP4, a time a few frames before a
keyframe with leading frames gives that later keyframe. HDR video is tone-mapped to SDR on
the CPU, after scaling, since without it a still looks flat; the GPU converts video
through VA-API, and `hwupload` hands it the frames it could not decode itself. Read this
before changing `grabFrame`, `toneMap`, `shareVideoFilters`, or the VA-API options in
`momentVideo`, `cutMoment` and `copyToShare`.

Describes FFmpeg 7.1.5 and the server at commit `8a6a7a3` (2026-11-27). The findings were
comments in `media.go`, `main.go`, `shares.go` and their tests; a number such as #11 is
the issue one came from. What the server does was checked against the code. What FFmpeg or
the GPU does, and every measurement, is recorded from the comments unless a test is named.
How a seek finds its keyframe is in [seeking-and-cutting.md](seeking-and-cutting.md), and
what a Moment and a Share copy hold in [mp4-and-codecs.md](mp4-and-codecs.md).

## Words

| Word | Meaning here |
|---|---|
| Still | A JPEG of one frame: a thumbnail or a poster. |
| Transfer | How a video's values stand for light. ffprobe gives it as `color_transfer`, such as `smpte2084`, HDR10's. |
| HDR | Video whose transfer is PQ or HLG. Any other is SDR here. |
| Tone mapping | Bringing HDR's range of light into SDR's. |
| VA-API | The interface FFmpeg reaches the GPU's video decoder and encoder through. The server opens it at `/dev/dri/renderD128`. |

## A still is a keyframe

`grabFrame` makes a JPEG, a given width at most, of the keyframe at or before a time in
the Source's own time, with the exception below. The route `GET /api/source/thumbnail`
asks it for a Trimmer thumbnail, the route `GET /api/moments/{title}/poster` for a
Moment's poster, at 0, and `sendCopy` (in `shares.go`) for a Share copy's poster, at 0.

- **A keyframe, not the frame asked for (#11).** A keyframe decodes alone, in a fraction
  of a second. Decoding up to the frame at the time asked could take 6 s.
- **Two options make FFmpeg give the keyframe (#11).** `-noaccurate_seek` starts from the
  keyframe, and `-fps_mode passthrough` writes it, rather than the frame FFmpeg would
  decode up to at that time.
- **Slice threads** (`-thread_type slice`). Frame threads would decode several frames to
  give the first. At 4K that takes a third longer than slice threads, with twice the CPU.
- **Which keyframe.** `grabFrame` aims `-ss` at the time plus `seekEarly`, so in Matroska
  it lands on the keyframe at or before the time. On an MP4 `seekEarly` is 0, and a time
  up to a few frames before a keyframe with leading frames lands on that keyframe, after
  the time (#11, in [seeking-and-cutting.md](seeking-and-cutting.md)).
- **In the shape it plays in.** The scale filter counts the pixels' shape (`sar`, `dar`),
  and keeps both sides even.
- **Thumbnails stay in the cache.** `cached` keeps each in app data and never removes one.
  A thumbnail is a few KB, one for each pixel of the seek bar hovered over, so a few MB a
  Source at most.

Relied on by: `grabFrame`, and through it the two routes and `sendCopy`.
`TestThumbnailIsTheKeyframeAtOrBeforeTheTime` and `TestPosterIsTheMomentsFirstFrame` pin
which frame a still shows.

## Tone mapping

`hdrTransfers` holds the transfers of HDR video, by FFmpeg's name: PQ (`smpte2084`), which
HDR10 and Dolby Vision's base layer use, and HLG (`arib-std-b67`). HDR shown as it is
looks flat, so a still of it is tone-mapped to SDR, by the filters `toneMap` gives. They
run on the CPU.

- **After scaling.** `grabFrame` scales first, so the CPU tone-maps a still's width in
  pixels, not the Source's.
- **BT.2020 is set, not read.** HDR is always BT.2020. zscale needs it set, and some files
  tag their transfer alone.

How the tests tell a tone-mapped still: `shownFrame` in `media_test.go` compares a still
with its frame as decoded, by the `psnr` filter's mean squared error. An SDR still differs
by about 5, which is JPEG's loss. An HDR10 still differs by about 3,000 when tone-mapped,
and by about 200 when not. The tests take a difference over 1,000 as tone-mapped.

Relied on by: `toneMap`, `grabFrame`, `shareVideoFilters`.
`TestThumbnailIsTheKeyframeAtOrBeforeTheTime` and `TestPosterIsTheMomentsFirstFrame` pin
that an HDR10 still is tone-mapped and an SDR one is not.

## VA-API on the Umbrel

The image carries Intel's free VA-API driver, Debian's `intel-media-va-driver` (`iHD`),
and `umbrel/host-run.sh` fetches the same version for a host run. The server converts
video on the GPU in two places, both through the device `/dev/dri/renderD128`:

- **A Moment** whose video doesn't play untouched (`cutMoment` with `momentVideo`): FFmpeg
  decodes on the CPU, uploads the frames (`format=p010le,hwupload`), and encodes with
  `hevc_vaapi`.
- **A Share copy** whose video doesn't fit (`copyToShare` with `shareVideoFilters`):
  FFmpeg decodes on the GPU (`-hwaccel vaapi`), scales there, and encodes with
  `h264_vaapi`.

`hwupload` uploads the frames the GPU couldn't decode, such as those of H.264 High 10. So
a Share copy's filters put `format=nv12|vaapi,hwupload` (`format=p010le|vaapi,hwupload`
for HDR) before the GPU scales, which takes a frame that is on the GPU already or one that
is not. Only an `fps=` filter comes before it, for video over 30.01 frames a second.

Relied on by: `momentVideo`, `cutMoment`, `shareVideoFilters`, `copyToShare`.
