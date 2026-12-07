# Background play of a Moment in Safari and Chrome

**In brief.** On iOS, WebKit stops an audible `<video>` the moment Safari leaves the
screen: locking the phone or switching apps interrupts it, and only Picture-in-Picture
(app switch only, not lock) or AirPlay exempts it. A selected other Safari tab, macOS
Safari (hidden tab, minimised window) and Chrome on the Mac all keep an audible video
playing, while a muted video is paused while hidden everywhere. WebKit classifies media by
element tag, not file content: an `<audio>` element playing the very same MP4 counts as
`Audio`, which iOS never restricts. So the player hands the sound to an `<audio>` element
on the same file, unlocked by the tap that opens it, once the browser has paused the video
of a hidden page, and takes it back on return.

**Status.** The research is of 2026-11-24 and came with pull request #198. *What the
player does* and *Open questions* describe `web/src/MomentPlayer.tsx` at commit `8a6a7a3`
(2026-11-27), after pull requests #218, #220 and #226. A finding marked as a comment was a
comment in `web/src/MomentPlayer.tsx`, `worker/worker.js`, `web/checks/` or
`umbrel/iphone/index.html`. The owner's iPhone check of 2026-11-27 is recorded on issue
#197.

Sources: WebKit `main` at
[`0011bd428b18`](https://github.com/WebKit/WebKit/commit/0011bd428b18545ccec355cb51fceb6baf7ff27d)
(2026-11-24), linked as `WK/<path>#L<n>`, which stands for
`https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/<path>#L<n>`.
Chromium `main` at
[`97feb33bbef4`](https://github.com/chromium/chromium/commit/97feb33bbef41165def2b59679d1f710a67c5615)
(2026-11-24). Shipping Safari lags `main`: Safari 27.2 (macOS 27.2, iOS 27.2) shipped
2026-10-26; Safari 27.3 is in beta
([27.2 notes](https://developer.apple.com/documentation/safari-release-notes/safari-27_2-release-notes),
[27.3 beta notes](https://developer.apple.com/documentation/safari-release-notes/safari-27_3-release-notes)).
The code paths below are old and stable except where a version is named.

## Cases

| Case | iOS Safari (audible `<video>`) | macOS Safari | Source |
|---|---|---|---|
| 1. iPhone locked | Paused (`SuspendedUnderLock` interruption); PiP does not exempt it | n/a | [MediaSessionManagerIOS.mm#L91](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WebCore/platform/audio/ios/MediaSessionManagerIOS.mm#L76-L92), [MediaSessionManagerInterface.cpp#L332](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WebCore/platform/audio/MediaSessionManagerInterface.cpp#L332-L348) |
| 2. Switch app | Paused (`EnteringBackground`) unless in PiP or AirPlay | n/a | same, plus [HTMLMediaElement.cpp#L10036](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WebCore/html/HTMLMediaElement.cpp#L10036-L10094) |
| 3. Other Safari tab | Keeps playing with sound (page hidden only) | n/a | [MediaElementSession.cpp#L315](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WebCore/html/MediaElementSession.cpp#L315-L351), [UnifiedWebPreferences.yaml#L5428](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WTF/Scripts/Preferences/UnifiedWebPreferences.yaml#L5428-L5431) |
| 4. Tab hidden / minimised | n/a | Keeps playing with sound; macOS sets no media restrictions | [MediaSessionManagerInterface.cpp#L131](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WebCore/platform/audio/MediaSessionManagerInterface.cpp#L131-L138) |
| 5. PiP | Supported on iPhone Safari (not Home Screen web apps); `loop` and `src` changes keep the window | Supported | see PiP below |
| 6. Media Session | Title, artwork and the registered actions on lock screen and Control Center; a remote play runs with a user gesture | Same, in Now Playing | see Media Session below |
| 7. Muted video | Paused while hidden on both (silent playback suspended), resumed when shown | same | [MediaElementSession.cpp#L331](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WebCore/html/MediaElementSession.cpp#L331-L340) |
| 8. Chrome on Mac | n/a | Audible video keeps playing (video track dropped after 10 s hidden); muted video paused | [web_media_player_impl.cc#L3712](https://github.com/chromium/chromium/blob/97feb33bbef41165def2b59679d1f710a67c5615/third_party/blink/renderer/platform/media/web_media_player_impl.cc#L3712-L3755) |

## How WebKit decides

**Media type.** Once metadata is in, `HTMLMediaElement::mediaType()` returns `VideoAudio`
if `hasVideo() && canProduceAudio()`, `Video` if it only has video (a muted video counts as
`Video`, since `canProduceAudio()` is false when muted), else `Audio`
([HTMLMediaElement.cpp#L9820](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WebCore/html/HTMLMediaElement.cpp#L9820-L9838),
[#L9858](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WebCore/html/HTMLMediaElement.cpp#L9858-L9888)).
`hasVideo()` is `false` on the base class
([HTMLMediaElement.h#L213](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WebCore/html/HTMLMediaElement.h#L213))
and only `HTMLVideoElement` asks the player
([HTMLVideoElement.h#L188](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WebCore/html/HTMLVideoElement.h#L188)).
**An `<audio>` element is therefore `Audio` even when its file has a video track.**

**iOS restrictions** (`MediaSessionManageriOS::resetRestrictions`,
[#L76-L92](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WebCore/platform/audio/ios/MediaSessionManagerIOS.mm#L76-L92)):
`VideoAudio`: ConcurrentPlaybackNotPermitted, BackgroundProcessPlaybackRestricted,
SuspendedUnderLockPlaybackRestricted. `Video` and `WebAudio`: BackgroundProcessPlaybackRestricted
(plus BackgroundTabPlaybackRestricted for `Video` on devices under 1 GB RAM). `Audio`: none.
macOS adds nothing to the empty base set.

**Transitions.** `applicationDidEnterBackground(suspendedUnderLock)` interrupts each session
with `SuspendedUnderLock` if locked and restricted, else `EnteringBackground` if
background-restricted
([#L332-L348](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WebCore/platform/audio/MediaSessionManagerInterface.cpp#L332-L348));
the lock flag comes from the UIKit notification's `isSuspendedUnderLock`
([MediaSessionHelperIOS.mm#L575](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WebCore/platform/audio/ios/MediaSessionHelperIOS.mm#L575-L585)).
An interruption pauses the element unless `shouldOverrideBackgroundPlaybackRestriction`
says no ([PlatformMediaSession.cpp#L204](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WebCore/platform/audio/PlatformMediaSession.cpp#L204-L228)).
The overrides: for `EnteringBackground`, external playback (AirPlay), CarPlay, PiP,
MediaStream cases; for `SuspendedUnderLock`, only external playback, CarPlay and
MediaStream audio, **not PiP**
([HTMLMediaElement.cpp#L10036-L10094](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WebCore/html/HTMLMediaElement.cpp#L10036-L10094)).
Returning to the foreground ends the interruption with `MayResumePlaying`, so an
interrupted video restarts by itself unless the page paused it
([#L314-L330](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WebCore/platform/audio/MediaSessionManagerInterface.cpp#L314-L330)).

**Page hidden (tab switch, minimise, and also app background).**
`MediaElementSession::visibilityChanged` suspends playback that is not audible and resumes
it when shown; audible playback is only suspended when `RequiresPageVisibilityToPlayAudio`
is set, which defaults to `false`
([MediaElementSession.cpp#L315-L351](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WebCore/html/MediaElementSession.cpp#L315-L351),
[UnifiedWebPreferences.yaml#L5428](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WTF/Scripts/Preferences/UnifiedWebPreferences.yaml#L5428-L5431)).
An element in PiP or fullscreen is never "hidden"
([HTMLMediaElement.cpp#L7554](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WebCore/html/HTMLMediaElement.cpp#L7554-L7566)).
While audible, the UI process holds a foreground assertion on the page's process and keeps
it 10 s after audio stops
([WebPageProxy.cpp#L4175](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WebKit/UIProcess/WebPageProxy.cpp#L4175-L4189),
[#L598](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WebKit/UIProcess/WebPageProxy.cpp#L598)).

**Starting audible playback while hidden.** New on `main` (bug
[310600](https://bugs.webkit.org/show_bug.cgi?id=310600), commit
[a09645c2ee](https://github.com/WebKit/WebKit/commit/a09645c2ee), 2026-09-30; listed in the
Safari 27.3 beta notes as "Fixed paused video starting to play again without user
interaction in a hidden or minimized window", so **not in 27.2**): a `play()` of a paused,
audible element in a hidden document needs a gesture, except when another element of the
document is playing audio, when this element or another stopped playing audibly in the last
10 s, or for an autoplay load started in those 10 s
([MediaElementSession.cpp#L1248-L1283](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WebCore/html/MediaElementSession.cpp#L1248-L1283),
default on: [WebPreferencesDefaultValues.cpp#L365](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WebKit/Shared/WebPreferencesDefaultValues.cpp#L365-L368)).
A Queue moving to its next Moment on `ended` falls inside the 10 s window. Safari 27 also
fixed "media playback could not move to the next item in a playlist when the tab was in
the background" (172676372,
[27 notes](https://developer.apple.com/documentation/safari-release-notes/safari-27-release-notes)).

**Gesture unlock on iOS.** iOS requires a gesture for audible playback
(`RequiresUserGestureForAudioPlayback`, [yaml#L5433](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WTF/Scripts/Preferences/UnifiedWebPreferences.yaml#L5433-L5440)).
A `play()`, `load()` or `src` change made inside a gesture lifts that restriction for that
element for good
([HTMLMediaElement.cpp#L9525](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WebCore/html/HTMLMediaElement.cpp#L9525-L9550),
[#L1743](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WebCore/html/HTMLMediaElement.cpp#L1738-L1745),
[#L4724](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WebCore/html/HTMLMediaElement.cpp#L4724-L4731)).
The unlock is per element, so a second element must be touched during the play tap.

## Picture-in-Picture

- iPhone Safari has had the standard PiP API since iOS 14
  ([WebKit blog](https://webkit.org/?p=11340)); on
  `main` `ENABLE_PICTURE_IN_PICTURE_API` is on for iOS and macOS
  ([PlatformEnableCocoa.h#L805](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WTF/wtf/PlatformEnableCocoa.h#L805-L807)),
  `PictureInPictureAPIEnabled` and `VideoPresentationModeAPIEnabled` default to true
  ([yaml#L5070](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WTF/Scripts/Preferences/UnifiedWebPreferences.yaml#L5070-L5080),
  [#L7040](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WTF/Scripts/Preferences/UnifiedWebPreferences.yaml#L7040-L7046)).
  Feature-detect with `webkitSupportsPresentationMode('picture-in-picture')`, not
  `document.pictureInPictureEnabled`: in a Home Screen web app the latter is true while PiP
  fails ([bug 303885](https://bugs.webkit.org/show_bug.cgi?id=303885), open).
- `requestPictureInPicture()` needs transient activation, `readyState > HAVE_NOTHING` and a
  video track
  ([HTMLVideoElementPictureInPicture.cpp#L99](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WebCore/Modules/pictureinpicture/HTMLVideoElementPictureInPicture.cpp#L99-L129));
  27.3 makes it consume that activation.
- `loop`: PiP shows the same element's player, so `loop` behaves as inline. Changing `src`:
  only a load with no source exits PiP
  ([HTMLMediaElement.cpp#L1971](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WebCore/html/HTMLMediaElement.cpp#L1958-L1973));
  a new URL keeps the window (a site quirk aside,
  [#L1647](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WebCore/html/HTMLMediaElement.cpp#L1647)).
- In PiP, an app switch keeps playing; a lock still pauses (see overrides above).
- No automatic PiP from inline: the IDL has no `autopictureinpicture`
  ([HTMLVideoElement.idl](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WebCore/html/HTMLVideoElement.idl)),
  and AVKit auto-PiP needs the video playing and in fullscreen (or WebKit's internal
  standby) ([VideoPresentationInterfaceAVKitLegacy.mm#L871](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WebCore/platform/ios/VideoPresentationInterfaceAVKitLegacy.mm#L871-L874)).
- WebKit answers no to `webkitSupportsPresentationMode` until the element has loaded a
  file (a comment; pull request #220). So `offersPictureInPicture` asks the player's own
  `<video>`, at its `loadedmetadata`.

## Media Session

- Now Playing gets `MediaMetadata` title and artwork (sent as image data)
  ([MediaSessionManagerCocoa.mm#L452](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WebCore/platform/audio/cocoa/MediaSessionManagerCocoa.mm#L452-L470));
  each `setActionHandler` maps to a remote command, `nexttrack`/`previoustrack` included
  ([MediaSession.cpp#L80](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WebCore/Modules/mediasession/MediaSession.cpp#L80-L95)).
  An `<audio>` element qualifies once longer than 0.95 s and not muted
  ([MediaElementSession.cpp#L758](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WebCore/html/MediaElementSession.cpp#L758-L776),
  [#L1462](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WebCore/html/MediaElementSession.cpp#L1462-L1471)).
- Remote commands go to the page's handlers if any, else to the element
  ([MediaElementSession.cpp#L1560](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WebCore/html/MediaElementSession.cpp#L1560-L1623)),
  and both run inside a user gesture
  ([MediaSession.cpp#L424](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WebCore/Modules/mediasession/MediaSession.cpp#L404-L430),
  [HTMLMediaElement.cpp#L9975](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WebCore/html/HTMLMediaElement.cpp#L9971-L9980)).
- A lock-screen play on a video paused by the lock: iOS does not set
  `InterruptedPlaybackNotPermitted`, so admission goes through and the session becomes
  Playing again
  ([MediaSessionManagerInterface.cpp#L546](https://github.com/WebKit/WebKit/blob/0011bd428b18545ccec355cb51fceb6baf7ff27d/Source/WebCore/platform/audio/MediaSessionManagerInterface.cpp#L537-L577)).
  Nothing re-interrupts it until the next background transition, so on paper the sound then
  continues; only a device can confirm.
- WebKit sends every remote command to the page once it has any handler (a comment). The
  player needs `pause`, so it sets `play` and `seekto` too.
- WebKit's Now Playing prefers an unmuted `<video>`, paused or not, to the `<audio>` (a
  comment). So the `<video>` is muted once its sound is handed on.

## When iOS pauses the video

- **On a lock, iOS may pause the video before the page hears it is hidden; on an app
  switch, after** (comments). `hideWhile` in `web/checks/background.html` pauses the video
  in each order, and `hideWhile` in `web/checks/share.js` as on a lock.
- **A muted video that leaves the screen may be paused too** (a comment). The iPhone
  check's `<video>` stays fixed in a corner of the screen for that reason.

## Chrome on the Mac

`ShouldPausePlaybackWhenHidden` keeps audible playback and pauses video with no unmuted
audio; muted-audio pausing and background suspend are Android defaults only
([web_media_player_impl.cc#L3712-L3755](https://github.com/chromium/chromium/blob/97feb33bbef41165def2b59679d1f710a67c5615/third_party/blink/renderer/platform/media/web_media_player_impl.cc#L3712-L3755),
[media_switches.cc#L891](https://github.com/chromium/chromium/blob/97feb33bbef41165def2b59679d1f710a67c5615/media/base/media_switches.cc#L891-L897)).
After 10 s hidden, a non-streaming audio+video file has its video track disabled
([#L3793-L3816](https://github.com/chromium/chromium/blob/97feb33bbef41165def2b59679d1f710a67c5615/third_party/blink/renderer/platform/media/web_media_player_impl.cc#L3793-L3816)).

## Ways round on iOS

| Option | Works locked | Works app switch | Gesture | From `visibilitychange`/`pagehide` |
|---|---|---|---|---|
| (a) Hand off to `<audio>`, same file | Yes, `Audio` is unrestricted | Yes | Element must be unlocked in the play tap | Yes on 27.2; on 27.3+ allowed while the video still plays or within 10 s after it stopped |
| (b) `<audio>` on an audio-only rendition | Yes | Yes | Same as (a) | Same as (a) |
| (c) Lock-screen play resumes the `<video>` | Only after the owner presses play, every lock | Same | Remote command is a gesture | n/a |
| (d) PiP | No, lock pauses | Yes | Tap to enter; no auto-PiP inline | No, needs activation |
| (e) AirPlay / `x-webkit-airplay` | Only while routed to a device | Same | Picker needs a tap | n/a |

(a) and (b) behave the same in WebKit, since the tag decides the type; (b) only saves
bandwidth: an `<audio>` on the MP4 still downloads the interleaved video bytes.

**Recommended and taken: (a), with Media Session and a PiP button.** The owner decided for
it on #197 (2026-11-26). As first recommended, and as #218 built it, the hand-off ran at
every `visibilitychange` to hidden: seek the `<audio>` to the video's time, play it, pause
the video. Desktop browsers keep a hidden tab's audible video playing, so there each tab
switch paused, seeked and restarted it for nothing, with a gap (issue #224). Since #226
the player hands off only once the browser has paused the video. (b) is still the move if
downloads over cellular matter: #218 records that every Play fetches its file twice.

## What the player does

`MomentPlayer` holds a `<video>` and an `<audio>` on the same file, both with
`preload="auto"`, and with `loop` when one Moment plays.

- **In the tap that opens it**, it plays the `<video>` and calls `load()` on the
  `<audio>`, which unlocks it.
- **Hidden, the video is left playing.** `handOffSound` runs when the video pauses while
  the page is hidden, other than at its end, or when the page hides within a second of
  the video's pause (`LOCK_PAUSE_GRACE_MS`). It does nothing when the sound is off, in
  PiP, on AirPlay, or after a pause the owner asked for through the media session while
  the video still held the Moment: a media key on a hidden desktop tab, say.
- **The hand-off.** The `<audio>` seeks to the video's time and plays, and the video is
  paused and muted. The page's own pause keeps the video from restarting by itself on
  return. If the `<audio>` refuses to play, the video takes the sound back.
- **Shown again**, `followVisibility` unmutes the video, seeks it to the `<audio>`'s time
  and plays it, or leaves it paused if the `<audio>` was, then pauses the `<audio>`.
- **A Queue** moves on at the `ended` of whichever element holds the Moment, and plays the
  next Moment on that element, inside the 10 s window and the 10 s process assertion.
- **The lock screen** gets the title, the Source's name and the poster, with previous and
  next in a Queue. `play`, `pause` and `seekto` go to whichever element holds the Moment.
- **The share page** (`player` in `worker/worker.js`, pull requests #214 and #216) hands
  off the same way, but still at every hide while its video plays with sound, and its
  `<audio>` is loaded by the tap that turns the sound on.

Relied on by: `handOffSound`, `followVisibility`, `offersPictureInPicture`. The background
check pins it in WebKit and Chrome on the Mac: a video paused as on a lock or an app
switch hands its sound on, the Moment loops, a Queue moves on, a video left playing is
never paused, and the player comes back where it was. The share page check pins its page.

## Open questions

The first five are closed, by the owner's iPhone check of 2026-11-27 in Safari (#197)
unless a comment is named. That check ran #218's player; of #226's on the iPhone the owner
said "seems OK" (#224).

1. *Does `visibilitychange` fire before the lock pauses the video, and is the gap
   audible?* On a lock iOS may pause the video first, on an app switch after (comments);
   the player takes both orders. The gap is under a second, audible, and accepted.
2. *Does `audio.play()` succeed from that handler?* Yes. Which iOS the phone ran was not
   recorded (question 7), so whether 27.3's rule was met is not known.
3. *Does the `<audio>` keep looping and move a Queue on while locked?* Yes: a Moment
   looped and a Queue moved on twice while hidden, for over a minute.
4. *Does a lock-screen play on an interrupted `<video>` keep the sound going?* Not tried:
   (a) made it unnecessary.
5. *Artwork and next/previous on the lock screen?* It shows the poster and the title; next
   and previous were not reported. On #218's player PiP worked only once the Moment had
   gone full screen, since the top bar had no button (issue #219); since #220 the top
   bar's button pops the Moment out, checked on the owner's iPhone on 2026-11-27.

Still open. All but 9 need the iPhone check (`umbrel/host-run.sh iphone`):

6. A Home Screen web app: PiP is out there (bug 303885), and its background sound has not
   been checked.
7. Which iOS 27.x the phone runs: the check did not record it. The Mac ran macOS 27.2.1
   with Safari 27.2 and Chrome 158.0.8127.89 (2026-11-24).
8. A lock while in PiP: iOS pauses the video and `handOffSound` does nothing in PiP, so on
   paper the sound stops.
9. Any pause the browser makes while the page is hidden hands the sound on, not only
   iOS's: one for a lost audio route, say (raised on #224).
10. Whether the lock screen still shows skip buttons for a single Moment, now that the
    page has handlers but none for `seekforward` or `seekbackward` (raised on #224).
