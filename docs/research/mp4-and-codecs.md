# What the server writes into its MP4s

**In brief.** The server writes three MP4s: the Trimmer's live stream, a Moment and a
Share copy. A Moment copies each stream that plays as it is in Safari on the Mac, Safari
on the iPhone and Chrome on the Mac, and converts any other: video to HEVC on the GPU,
audio to AAC. The Trimmer's stream copies the video whatever it is, so it is not what a
Save writes for FLAC deeper than 16 bits, nor, since pull requests #71 and #72, for HEVC
tagged `hev1` and for VP9. Read this before changing `untouched`, `copyVideo`,
`momentVideo`, `audioArgs`, `streamSource`, `cutMoment` or `codecs`, which reads the codec
strings MediaSource needs from the stream's own header.

Describes FFmpeg and ffprobe 7.1.5 and the server at commit `8a6a7a3` (2026-11-27). The
findings were comments in `media.go`, `shares.go`, their tests and `web/checks/codec.mjs`;
a number such as #11 is the issue one came from, but for #71 and #72, the pull requests
that closed issues #39 and #40. What the server does was checked against the code. What
FFmpeg, ffprobe, a browser or a decoder does is recorded from the comments unless a test
is named. Where a Moment starts and ends, and what a clean end is, are in
[seeking-and-cutting.md](seeking-and-cutting.md); the GPU's part in converting is in
[frames-hdr-and-gpu.md](frames-hdr-and-gpu.md).

## Words

| Word | Meaning here |
|---|---|
| The three targets | Safari on the Mac, Safari on the iPhone, and Chrome on the Mac (#13). |
| Copy, convert | A copy takes a stream's packets as they are (`-c copy`). Converting decodes them and encodes them again. |
| Box | An MP4 is a run of boxes, each with a size and a four-letter type. The `moov` describes the tracks, and is the file's index. |
| Sample entry | The box in a track's `stsd` that names what the track holds, such as `avc1`, `hvc1` or `mp4a`. For a stream in an MP4 it is ffprobe's `codec_tag_string`. |
| Fragmented MP4 | An MP4 whose `moov` describes the tracks alone, with the media after it in fragments, a `moof` and an `mdat` each. |

## What plays untouched: #13's table

`untouched` holds what plays as it is on all three targets (#13), with codecs and profiles
by FFmpeg's names:

| Codec, by FFmpeg's name | Plays untouched |
|---|---|
| `h264` | With the profile Constrained Baseline, Baseline, Main, High or High 10 |
| `aac` | With the profile LC, HE-AAC or HE-AACv2 |
| `hevc`, `av1`, `opus`, `flac` | Always |
| Any other | Never |

A Moment copies a stream that plays untouched and converts any other. A new device or
browser changes the table, not the rule.

The Trimmer plays the video both Mac browsers decode: what plays untouched, and VP9.
Otherwise `cantPlay` says why, and the stream's route refuses the Source. A Save does not
ask `cantPlay`: it converts any video that doesn't play untouched.

Relied on by: `untouched`, and through it `audioArgs`, `momentVideo`, `cantPlay`,
`framesAround` and `cutMoment`. The codec check (`web/checks/codec.mjs`) plays videos
FFmpeg makes against the table, in WebKit and in Chrome on the Mac.

## The Trimmer's stream against a Save

The Trimmer's stream does not carry what a Save writes. The code at `8a6a7a3`:

| The Source's stream | In the Trimmer's stream (`streamSource`) | In a Moment (`cutMoment`) |
|---|---|---|
| Video that plays untouched, other than HEVC | Copied | Copied |
| HEVC whose sample entry isn't `hev1`, such as any from Matroska | Copied, as `hvc1` | Copied, as `hvc1` |
| HEVC whose sample entry is `hev1` | Copied, still `hev1` | Copied, as `hvc1` |
| HEVC whose `hvcC` holds no parameter sets, in either row above | Copied as it is | Also passed through `hevc_mp4toannexb`, so that its `hvcC` holds them |
| VP9 | Copied, as `vp09` | Converted to HEVC Main 10, as `hvc1` |
| Other video, such as H.264 High 4:2:2 or MPEG-2 | Never streamed: the Trimmer can't play it | Converted to HEVC Main 10, as `hvc1` |
| Audio that plays untouched, other than FLAC | Copied | Copied |
| FLAC of 16 bits or less | Copied | Copied, with its frame sizes set to unknown |
| FLAC deeper than 16 bits | Converted to 16-bit FLAC | Copied, with its frame sizes set to unknown |
| Other audio | Converted to AAC | Converted to AAC, by the same options |

The stream is also fragmented MP4 in the Source's own time, where a Moment is a plain MP4
that starts at 0.

Three comments in `media.go`, on `untouched`, in `streamSource` and on `cutMoment`, said
the stream carries what a Save does, but for 24-bit FLAC. That was so until #71: both went
through `copyVideo`. #71 gave a Save `momentVideo`, which writes HEVC as `hvc1`, and #72
made a Save convert video that doesn't play untouched. ADR-0003 says the same as the
comments did, that the preview carries the streams the Moment will get, and the code
differs from it in the same rows. The comment on `cutMoment` also named one value returned
where it returns two: the keyframe's time and the last frame's.

Relied on by: `copyVideo` and `streamSource` for the stream, `momentVideo` and `cutMoment`
for a Moment, `audioArgs` for both. `TestStreamCarriesWhatAMomentWill` pins the stream's
column.

## The Trimmer's stream

`streamSource` writes the Source as fragmented MP4 in the Source's own time (#11,
ADR-0003).

- **The Source's own time.** Three output options keep it: `-avoid_negative_ts disabled`,
  `-use_editlist 0` and `-movflags frag_keyframe+empty_moov+default_base_moof+frag_discont`.
  Dropping any one of them shifts the stream's times and fails
  `TestStreamIsFragmentedMP4InTheSourcesOwnTime`. The code also passes `-copyts` before
  the input.
- **Fragments of a second at most** (`-frag_duration 1000000`), so the first frame shows
  within a second.
- **Its boxes.** The header (`ftyp`, `moov`), then a `moof` and an `mdat` for each
  fragment, 6 or more for 6 s, and once the stream ends, an index of them (`mfra`).
- **Its times.** The video's packets are at the Source's own times. The audio's are within
  a millisecond of them: Matroska keeps times in milliseconds, and the stream keeps its
  audio's in samples.

Relied on by: `streamSource`. `TestStreamIsFragmentedMP4InTheSourcesOwnTime` pins it.

## HEVC: `hvc1`, `hev1` and the parameter sets

HEVC needs its parameter sets (a VPS, an SPS and a PPS) before its first frame. They sit
in the sample entry's `hvcC` box, in the stream, or in both.

- **`hvc1` for Safari.** HEVC from Matroska has no sample entry of its own, and MP4's
  default is `hev1`, which Safari won't play as a file. So the server asks for `hvc1`
  (`-tag:v hvc1`).
- **In the stream, an MP4 Source's `hev1` stays** (#11). Its parameter sets may be in the
  stream alone, and retagged, its `hvcC` comes out empty.
- **In a Moment, HEVC is always `hvc1`** (#71). An `hvcC` of 23 bytes or less holds no
  parameter sets. For such a Source `momentVideo` adds `-bsf:v hevc_mp4toannexb`: Annex B
  lets the muxer rebuild the `hvcC` from the stream's.

Relied on by: `copyVideo`, `momentVideo`. `TestSaveGivesHEVCAsHvc1WithItsParameterSets`
pins the Moment: from an `hev1` Source, and from one whose `hvcC` was emptied, it is
`hvc1` and its `hvcC` holds all three sets.

## Audio

`audioArgs` gives FFmpeg's audio options for the stream and for a Moment alike: a copy
when the audio plays untouched, else AAC from FFmpeg's own encoder, with its channels
kept, at 128 kbps for each channel it carries (#13).

- **The channel layout is set** (`aacLayouts`, #11). Without it, FFmpeg writes 5.1 from
  AC-3, E-AC-3 or DTS with a program config element, which MediaSource refuses. So 6
  channels get `-ch_layout 5.1`. 7 and 8 channels get `7.1`: 6.1 has no AAC layout, so it
  goes to 7.1, its back channel shared by both back speakers. Mono and stereo need none.
- **FLAC deeper than 16 bits** is the stream's one audio exception (#11). ffprobe's
  `bits_per_raw_sample` is a FLAC's bit depth. Past 16, `streamSource` converts it to
  16-bit FLAC for WebKit's MediaSource. It plays as a file, so a Moment copies it.
- **FLAC frame sizes.** Apple's FLAC decoder fails on a frame larger than STREAMINFO says
  the largest is, which some releases understate. So once FFmpeg has written a Moment with
  FLAC, `unknownFLACFrameSizes` sets the smallest and largest frame sizes in its sample
  entry's STREAMINFO to 0, for unknown.
- **One track.** A stream or a Moment carries one audio track: the one chosen, else the
  first with the default disposition, else the first. In `TestSaveCutsTheMarkedMoment` the
  default is the first, and the second, AC-3, is chosen. A track chosen is counted from 0
  among the audio tracks, where ffprobe's `index` counts among all the Source's streams.
- **A track's name in the Trimmer.** `probeSource` names a track's codec as players do:
  FFmpeg's name in capitals, up to any `_`, so `aac` is AAC and `pcm_s24le` PCM. Where
  that won't do, `audioCodecs` has the name: AC-3, E-AC-3, TrueHD, Opus, Vorbis.

Relied on by: `audioArgs`, `streamSource`, `cutMoment`, `unknownFLACFrameSizes`.
`TestStreamCarriesWhatAMomentWill` pins the conversions, `TestSaveCopies24BitFLAC` the
Moment's FLAC.

## A Moment's file

`cutMoment` writes a plain MP4 with its index first (#10).

- **Tags.** Of the Source's tags only the audio's language comes along, so no title, no
  encoder and no phone's location (#10). Its `moments.*` tags say where it came from: the
  Source's name and path, its start and end there, and its audio track. Those times are
  the times in the file opened plus `origin.Start`, which is where a Moment starts in its
  Source when a Re-trim cuts from the Moment's own file, and 0 otherwise: so they are in
  the Source's own time. `creation_time` is set too, in FFmpeg's own form, to the
  microsecond.
- **Tags under any key.** With `use_metadata_tags` the MP4 holds tags under any key,
  rather than iTunes' few.
- **No timecode track.** A camera's timecode would come along as a track of its own.
  `-write_tmcd 0` leaves it out. The silent MP4 in `TestSaveCutsTheMarkedMoment` has one.
- **The rotation stays.** A phone's video filmed upright has frames that lie on their
  side, and a display matrix that turns them a quarter. A Moment keeps the matrix
  (`TestSaveKeepsTheSourcesRotation`).
- **HDR10's boxes stay**: `colr`, `mdcv` and `clli` (`TestSaveKeepsHDR10sBoxes`). The test
  encodes its Source twice, since a second encode lifts HDR10's metadata from the stream
  into the container.

Relied on by: `cutMoment`. `TestSaveRemembersWhereTheMomentCameFrom` pins the tags.

## Codec strings

`codecs` reads the codec string MediaSource takes for each track (RFC 6381) from the
track's sample entry, in the start of a stream up to its `moov`. That is what the browser
gets, so the strings always match the stream. `probeSource` reads them from a stream it
stops at its `moov`, and `typedStream` (in `main.go`) from each stream it sends.

A track's first sample entry comes after its `stsd`'s version, flags and count. The
entry's own boxes follow 78 bytes of fields in video, and 28 in audio. A box cut shorter
than its fields is an error, as is a sample entry not in this table.

| Sample entry | The string | In the tests |
|---|---|---|
| `avc1`, `avc3` | The entry's name, then the three bytes after `avcC`'s first, in hex | `avc1.64001e`; `avc1.6e001e` for High 10 |
| `hvc1`, `hev1` | From `hvcC`, as ISO 14496-15, E.3 has it: the profile space and profile, the compatibility flags in reverse, the tier and level, then the constraint flags up to the last that isn't 0 | `hvc1.1.6.L60.90` and `hev1.2.4.L60.90`, whose `90` is the constraint flags x265 sets: progressive, frames only |
| `av01` | From `av1C`, as AV1 in ISOBMFF, section 5 has it: the profile, level, tier and bit depth. The depth is 8, or 10 with `high_bitdepth`, or 12 with `twelve_bit` too | `av01.0.00M.08` |
| `vp09` | From `vpcC`, after its version and flags, as VP9 in ISOBMFF has it: the profile, level and bit depth | `vp09.00.20.08`, whose `20` is the level FFmpeg gives 320x240 at 24 fps |
| `mp4a` | `mp4a.40.` and the audio object type. It opens the AudioSpecificConfig, innermost of the descriptors that follow `esds`'s version and flags (ISO 14496-1). Each descriptor has a tag, a size in up to 4 bytes, then fields: FFmpeg writes 3 in the ES descriptor, and 13 in the decoder config | `mp4a.40.2` |
| `Opus`, `fLaC` | The entry's name, in that case | `Opus`, `fLaC` |

Relied on by: `codecs`, `probeSource`, `typedStream`.
`TestProbeTellsHowTheTrimmerOpensASource` pins the strings.

## The Share copy's sample entry

When `copyToShare` converts a Share copy's video, the encoder names itself in the MP4's
sample entry, which only a stream copy leaves blank (recorded from the comment). So the
conversion goes to a file of its own, and a second FFmpeg copies its streams into the
Share copy.

Relied on by: `copyToShare`.

## Reading ffprobe's and FFmpeg's lines

- **Side data adds fields to ffprobe's `csv` lines.** A packet's line gets more fields
  after the ones asked for, so `decodedTimes` in `media_test.go` takes its field from the
  front. A stream's line gets empty fields at its end, as with AC-3's side data, which
  `web/checks/codec.mjs` trims.
- **A `framemd5` line** has the stream, the decode and presentation times, the duration,
  the size and the hash, then any side data's. `packetHashes` in `saves_test.go` takes the
  hash.

## Cover art listed before the video

Some taggers write an MP4's `udta` box, which holds its cover art, before its tracks
rather than after. FFmpeg then lists the art before the video, so `readSource` takes the
first video that isn't cover art. The test's `artFirst` moves the `udta` there; the boxes
all stay inside the `moov`, so the file's offsets still point at its media.

Relied on by: `readSource`. `TestStreamCarriesTheVideoNotItsCoverArt` pins it.
