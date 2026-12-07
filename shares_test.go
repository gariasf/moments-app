package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image/jpeg"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestALinkGoesLiveForAMomentThatFits(t *testing.T) {
	home, _ := newHome(t)
	fake := newFakeBucket(t, appData(home))
	file := momentToShare(t, home, "Rain on the window", "-ac", "2")
	uploading, release := make(chan struct{}), make(chan struct{})
	fake.before("PUT", func(key string) {
		if strings.HasSuffix(key, ".mp4") {
			close(uploading)
			<-release
		}
	})
	server := serve(t, home)

	status, made := postLink(t, server, "Rain on the window", `{"name":"Mum","expiry":"7d"}`)
	if status != http.StatusAccepted || made.State != "preparing" || made.Name != "Mum" {
		t.Fatalf("POST a link: %d %+v, want %d and a link named Mum preparing", status, made, http.StatusAccepted)
	}
	select {
	case <-uploading:
	case <-time.After(time.Minute):
		t.Fatalf("after the link was made the bucket holds %q, never a share copy going up", fake.keys())
	}
	if listed := linksOf(t, server, "Rain on the window"); len(listed) != 1 || listed[0].State != "uploading" {
		t.Errorf("while the share copy goes up, the links are %+v, want one uploading", listed)
	}
	close(release)
	live := waitForLive(t, server, "Rain on the window", 1)[0]

	address := regexp.MustCompile(`^https://shared\.example\.com/([a-z2-7]{26})$`).FindStringSubmatch(live.Address)
	if address == nil {
		t.Fatalf("the live link's address is %q, want https://shared.example.com/<26 letters and digits>", live.Address)
	}
	if live.Expires == nil || live.Expires.Sub(live.Made) != 7*24*time.Hour || time.Since(live.Made) > time.Minute {
		t.Errorf("the link was made %v and expires %v, want made now and expiring 7 days later", live.Made, live.Expires)
	}
	token := address[1]
	keys := fake.keys()
	copyName := strings.TrimSuffix(strings.TrimPrefix(keys[0], "copies/"), ".jpg")
	if want := []string{"copies/" + copyName + ".jpg", "copies/" + copyName + ".mp4", "links/" + token}; !slices.Equal(keys, want) {
		t.Fatalf("the bucket holds %q, want %q", keys, want)
	}
	if !regexp.MustCompile(`^[a-z2-7]{26}$`).MatchString(copyName) || copyName == token {
		t.Errorf("the share copy is named %q, want a random name of its own", copyName)
	}

	var example, record map[string]any
	readJSON(t, readFile(t, "worker/examples/record.json"), &example)
	stored := fake.object("links/" + token)
	readJSON(t, stored.body, &record)
	if got, want := slices.Sorted(maps.Keys(record)), slices.Sorted(maps.Keys(example)); !slices.Equal(got, want) || stored.contentType != "application/json" {
		t.Errorf("the record holds %q as %q, want the example's %q as application/json", got, stored.contentType, want)
	}
	if record["title"] != "Rain on the window" || record["copy"] != copyName || record["expires"] != live.Expires.Format(time.RFC3339) {
		t.Errorf("the record is %v, want the title, the share copy %s and the expiry %v", record, copyName, live.Expires)
	}

	shareCopy := filepath.Join(t.TempDir(), "copy.mp4")
	if failure := os.WriteFile(shareCopy, fake.object("copies/"+copyName+".mp4").body, 0o644); failure != nil {
		t.Fatal(failure)
	}
	if got := probed(t, shareCopy, "v:0", "stream=codec_name,profile,pix_fmt"); got != "h264,High,yuv420p" {
		t.Errorf("the share copy's video is %s, want h264,High,yuv420p", got)
	}
	if got := probed(t, shareCopy, "a:0", "stream=codec_name,profile,channels,sample_rate"); got != "aac,LC,48000,2" {
		t.Errorf("the share copy's sound is %s, want aac,LC,48000,2", got)
	}
	for _, streamSpecifier := range []string{"V", "a"} {
		if !slices.Equal(packetHashes(t, shareCopy, streamSpecifier), packetHashes(t, file, streamSpecifier)) {
			t.Errorf("the share copy's %s packets differ from the Moment's, want them copied", streamSpecifier)
		}
	}
	if kinds := boxTypes(readFile(t, shareCopy)); slices.Index(kinds, "moov") > slices.Index(kinds, "mdat") {
		t.Errorf("the share copy's boxes are %q, want its index first", kinds)
	}
	if tags := formatTags(t, shareCopy); len(tags) > 3 || tags["major_brand"] == "" {
		t.Errorf("the share copy's container tags are %v, want only its brands", tags)
	}
	for _, streamSpecifier := range []string{"v:0", "a:0"} {
		if got := probed(t, shareCopy, streamSpecifier, "stream_tags"); !regexp.MustCompile(`^und,(Video|Sound)Handler,\[0\]\[0\]\[0\]\[0\]$`).MatchString(got) {
			t.Errorf("the share copy's %s tags are %q, want only what every MP4 carries", streamSpecifier, got)
		}
	}

	poster := fake.object("copies/" + copyName + ".jpg")
	imageConfig, failure := jpeg.DecodeConfig(bytes.NewReader(poster.body))
	if failure != nil || poster.contentType != "image/jpeg" || imageConfig.Width != 320 {
		t.Errorf("the poster is %d px wide as %q (%v), want a JPEG as wide as the Moment, 320 px", imageConfig.Width, poster.contentType, failure)
	}
	if kept := string(readFile(t, filepath.Join(home, "Moments/.moments/share-links.json"))); !strings.Contains(kept, token) || !strings.Contains(kept, "2026-01-02T03:04:05") {
		t.Errorf("the share-links file holds %s, want the link under the Moment's identity", kept)
	}
	if left := names(t, appData(home)); slices.ContainsFunc(left, func(name string) bool { return strings.HasPrefix(name, ".sharing-") }) {
		t.Errorf("app data holds %q, want the share copy gone once sent", left)
	}

	if status, _ := postLink(t, server, "Rain on the window", ``); status != http.StatusAccepted {
		t.Fatalf("POST a second link, with no body: %d", status)
	}
	listed := waitForLive(t, server, "Rain on the window", 2)
	if listed[0].Name != "" || listed[0].Expires.Sub(listed[0].Made) != 30*24*time.Hour || listed[1].Address != live.Address {
		t.Errorf("the links are %+v, want the second first, unnamed and expiring in 30 days, then the first", listed)
	}
	if added := fake.keys(); len(added) != 4 || !slices.Equal(added[:2], keys[:2]) {
		t.Errorf("after a second link the bucket holds %q, want one record more and the same share copy", added)
	}
}

func TestRefusesALinkWithoutSharingOrIdentity(t *testing.T) {
	home, _ := newHome(t)
	momentToShare(t, home, "Rain on the window", "-ac", "2")
	if status, _ := postLink(t, serve(t, home), "Rain on the window", `not JSON`); status != http.StatusConflict {
		t.Errorf("POST a link without share.env: %d, want %d", status, http.StatusConflict)
	}

	fake := newFakeBucket(t, appData(home))
	server := serve(t, home)
	if status, _ := postLink(t, server, "Tears of Steel (2012)", `{}`); status != http.StatusConflict {
		t.Errorf("POST a link for a Moment without an identity: %d, want %d", status, http.StatusConflict)
	}
	if status, _ := postLink(t, server, "Rain on the window", `{"expiry":"1y"}`); status != http.StatusBadRequest {
		t.Errorf("POST a link expiring in a year: %d, want %d", status, http.StatusBadRequest)
	}
	if keys := fake.keys(); len(keys) != 0 {
		t.Errorf("the bucket holds %q, want nothing", keys)
	}
}

func TestRefusesALinkForAMissingMomentAndALinkOrChangeThatIsntJSON(t *testing.T) {
	home, _ := newHome(t)
	newFakeBucket(t, appData(home))
	momentToShare(t, home, "Rain on the window")
	server := serve(t, home)

	if got, _ := postLink(t, server, "Rain on the window", `not JSON`); got != http.StatusBadRequest {
		t.Errorf("POST a link whose body isn't JSON: %d, want %d", got, http.StatusBadRequest)
	}
	for _, body := range []string{``, `not JSON`} {
		if got, _ := patchLink(t, server, "Rain on the window", "none", body); got != http.StatusBadRequest {
			t.Errorf("PATCH a link with the body %q: %d, want %d", body, got, http.StatusBadRequest)
		}
	}
	for _, body := range []string{`{}`, `not JSON`} {
		if got, _ := postLink(t, server, "Missing", body); got != http.StatusNotFound {
			t.Errorf("POST a link for a missing Moment with the body %s: %d, want %d", body, got, http.StatusNotFound)
		}
	}
	if got, _ := ask(t, server, http.MethodGet, "/api/moments/Missing/links", ""); got != http.StatusNotFound {
		t.Errorf("GET the links of a missing Moment: %d, want %d", got, http.StatusNotFound)
	}
}

func TestALinkThatCantBeRecordedIsNotMade(t *testing.T) {
	home, _ := newHome(t)
	fake := newFakeBucket(t, appData(home))
	momentToShare(t, home, "Rain on the window", "-ac", "2")
	server := serve(t, home)
	if failure := os.WriteFile(filepath.Join(home, "Moments/.moments"), nil, 0o644); failure != nil {
		t.Fatal(failure)
	}

	if status, _ := postLink(t, server, "Rain on the window", `{}`); status != http.StatusInternalServerError {
		t.Errorf("POST a link that can't be recorded: %d, want %d", status, http.StatusInternalServerError)
	}
	if listed := linksOf(t, server, "Rain on the window"); len(listed) != 0 {
		t.Errorf("the links are %+v, want none", listed)
	}
	if failure := os.Remove(filepath.Join(home, "Moments/.moments")); failure != nil {
		t.Fatal(failure)
	}
	postLink(t, server, "Rain on the window", `{"name":"Mum"}`)
	mum := waitForLive(t, server, "Rain on the window", 1)[0]
	shareCopy := copyOf(t, fake, mum.Token)
	if keys, want := fake.keys(), []string{"copies/" + shareCopy + ".jpg", "copies/" + shareCopy + ".mp4", "links/" + mum.Token}; !slices.Equal(keys, want) {
		t.Errorf("after the link that couldn't be recorded and one that could, the bucket holds %q, want only the second's, %q", keys, want)
	}
}

func TestSetsAsideAnUnreadableShareLinksFile(t *testing.T) {
	home, _ := newHome(t)
	newFakeBucket(t, appData(home))
	momentToShare(t, home, "Rain on the window", "-ac", "2")
	file := filepath.Join(home, "Moments/.moments/share-links.json")
	if failure := os.MkdirAll(filepath.Dir(file), 0o755); failure != nil {
		t.Fatal(failure)
	}
	if failure := os.WriteFile(file, []byte(`{"2026-01-02T03:04:05.000000Z": [`), 0o644); failure != nil {
		t.Fatal(failure)
	}
	server := serve(t, home)

	if got := string(readFile(t, file+".unreadable")); got != `{"2026-01-02T03:04:05.000000Z": [` {
		t.Errorf("the file set aside holds %s, want the unreadable one", got)
	}
	if listed := linksOf(t, server, "Rain on the window"); len(listed) != 0 {
		t.Errorf("the links are %+v, want none", listed)
	}
	postLink(t, server, "Rain on the window", `{}`)
	waitForLive(t, server, "Rain on the window", 1)
}

func TestLinksInTheShareLinksFileAreListedAndRevokedAfterAStart(t *testing.T) {
	home, _ := newHome(t)
	fake := newFakeBucket(t, appData(home))
	info, statError := os.Stat(momentToShare(t, home, "Rain on the window", "-ac", "2"))
	if statError != nil {
		t.Fatal(statError)
	}
	for _, key := range []string{"copies/currentcopy.mp4", "copies/currentcopy.jpg", "copies/replacedcopy.mp4", "copies/replacedcopy.jpg"} {
		fake.store(key, nil)
	}
	fake.store("counts/dadstoken", readFile(t, "worker/examples/counts.json"))
	mumsCounts := `{"plays":4,"watchedSeconds":600.5,"listenedSeconds":180,"loops":9,"lastPlay":"2026-11-25T08:00:00Z"}`
	inode := info.Sys().(*syscall.Stat_t).Ino
	kept := fmt.Sprintf(`{"2026-01-02T03:04:05.000000Z":{"copy":"currentcopy","sending":"unsentcopy","removing":"replacedcopy",`+
		`"madeFrom":{"sizeBytes":%d,"modified":%q},"failure":"Error parsing global options: Invalid argument","madeOnInode":%d,"links":[`+
		`{"token":"mumstoken","name":"Mum","made":"2026-11-01T10:00:00Z","expires":"2099-01-01T00:00:00Z","state":"live","counts":%s},`+
		`{"token":"dadstoken","name":"Dad","made":"2026-11-02T10:00:00Z","expires":null,"state":"revoked","ended":"2026-11-03T10:00:00Z","uncounted":true},`+
		`{"token":"failedtoken","made":"2026-11-04T10:00:00Z","expires":null,"state":"failed","error":"it has no video"}]}}`,
		info.Size(), info.ModTime().UTC().Format(time.RFC3339Nano), inode, mumsCounts)
	file := filepath.Join(home, "Moments/.moments/share-links.json")
	if failure := os.MkdirAll(filepath.Dir(file), 0o755); failure != nil {
		t.Fatal(failure)
	}
	if failure := os.WriteFile(file, []byte(kept), 0o644); failure != nil {
		t.Fatal(failure)
	}
	server := serve(t, home)

	waitForLinks(t, server, "Rain on the window", func(listed []shownLink) bool { return len(listed) == 3 && listed[1].Counts != nil })
	listed := strings.TrimSpace(get(t, server.URL+"/api/moments/"+url.PathEscape("Rain on the window")+"/links", "application/json"))
	if want := `[{"token":"failedtoken","made":"2026-11-04T10:00:00Z","expires":null,"state":"failed","error":"it has no video"},` +
		`{"token":"dadstoken","name":"Dad","made":"2026-11-02T10:00:00Z","expires":null,"state":"revoked","ended":"2026-11-03T10:00:00Z",` +
		`"counts":{"plays":3,"watchedSeconds":540,"listenedSeconds":180,"loops":7,"lastPlay":"2026-11-24T21:14:03Z"}},` +
		`{"token":"mumstoken","name":"Mum","made":"2026-11-01T10:00:00Z","expires":"2099-01-01T00:00:00Z","state":"stale",` +
		`"error":"Error parsing global options: Invalid argument","address":"https://shared.example.com/mumstoken","counts":` + mumsCounts + `}]`; listed != want {
		t.Errorf("the links are\n%s\nwant\n%s", listed, want)
	}
	var rewritten map[string]keptSharedMoment
	readJSON(t, readFile(t, file), &rewritten)
	if shared := rewritten["2026-01-02T03:04:05.000000Z"]; shared.Sending != "unsentcopy" || shared.MadeOnInode != inode ||
		shared.MadeFrom == nil || shared.MadeFrom.SizeBytes != info.Size() || !shared.MadeFrom.Modified.Equal(info.ModTime()) {
		t.Errorf("once started the share-links file holds %+v, want sending, madeFrom and madeOnInode as they were", shared)
	}

	if status, revoking := askLink(t, server, http.MethodPost, "Rain on the window", "mumstoken/revoke"); status != http.StatusAccepted || revoking.State != "revoking" {
		t.Fatalf("POST a revoke: %d %+v, want %d and Mum's link revoking", status, revoking, http.StatusAccepted)
	}
	eventually(t, "the Revoke to remove the share copy and all else from the bucket", fake.emptied)
}

func TestASurroundMomentsShareCopyHasStereoAndItsVideoCopied(t *testing.T) {
	home, _ := newHome(t)
	fake := newFakeBucket(t, appData(home))
	file := momentToShare(t, home, "Rain on the window", "-ac", "6", "-ar", "44100")
	server := serve(t, home)

	postLink(t, server, "Rain on the window", `{}`)
	waitForLive(t, server, "Rain on the window", 1)

	shareCopy := sharedCopy(t, fake)
	if got := probed(t, shareCopy, "a:0", "stream=codec_name,profile,channels,sample_rate"); got != "aac,LC,48000,2" {
		t.Errorf("the share copy's sound is %s, want aac,LC,48000,2", got)
	}
	if !slices.Equal(packetHashes(t, shareCopy, "V"), packetHashes(t, file, "V")) {
		t.Error("the share copy's video packets differ from the Moment's, want them copied")
	}
	if got := listSaves(t, server); len(got) != 0 {
		t.Errorf("the Saves are %+v, want the share copy left out", got)
	}
}

func TestAMomentWithoutSoundGetsASilentShareCopy(t *testing.T) {
	home, _ := newHome(t)
	fake := newFakeBucket(t, appData(home))
	file := filepath.Join(home, "Moments", "Quiet.mp4")
	ffmpeg(t, "-f", "lavfi", "-i", "testsrc2=size=320x240:rate=24", "-t", "2", "-c:v", "libx264", "-movflags", "+use_metadata_tags",
		"-metadata", "creation_time=2026-01-02T03:04:05.000000Z", "-metadata", "moments.source_name=Clip", "-metadata", "moments.source_path=Videos/Clip.mkv", file)
	server := serve(t, home)

	postLink(t, server, "Quiet", `{}`)
	waitForLive(t, server, "Quiet", 1)

	if got := probed(t, sharedCopy(t, fake), "a:0", "stream=codec_name,profile,channels,sample_rate"); got != "aac,LC,48000,2" {
		t.Errorf("the share copy's sound is %q, want silent aac,LC,48000,2", got)
	}
}

func TestAShareCopyNeedingTheGPUFailsWithoutOneAndCanBeRetriedOrDismissed(t *testing.T) {
	home, _ := newHome(t)
	fake := newFakeBucket(t, appData(home))
	momentToShare(t, home, "Rain on the window", "-ac", "2", "-pix_fmt", "yuv444p")
	server := serve(t, home)

	postLink(t, server, "Rain on the window", `{"name":"Mum"}`)
	oneFailed := func(listed []shownLink) bool { return len(listed) == 1 && listed[0].State == "failed" }
	failed := waitForLinks(t, server, "Rain on the window", oneFailed)[0]
	if want := "Error parsing global options: Invalid argument"; failed.Error != want || failed.Address != "" {
		t.Errorf("the failed link is %+v, want FFmpeg's error on finding no GPU, %q, and no address", failed, want)
	}

	if status, retried := askLink(t, server, http.MethodPost, "Rain on the window", failed.Token+"/retry"); status != http.StatusAccepted || retried.State != "preparing" || retried.Name != "Mum" {
		t.Fatalf("POST a retry: %d %+v, want %d and Mum's link preparing", status, retried, http.StatusAccepted)
	}
	failed = waitForLinks(t, server, "Rain on the window", oneFailed)[0]

	if status, _ := askLink(t, server, http.MethodDelete, "Rain on the window", failed.Token); status != http.StatusNoContent {
		t.Fatalf("DELETE the failed link: %d, want %d", status, http.StatusNoContent)
	}
	if listed := linksOf(t, server, "Rain on the window"); len(listed) != 0 {
		t.Errorf("after a dismiss the links are %+v, want none", listed)
	}
	if status, _ := askLink(t, server, http.MethodDelete, "Rain on the window", failed.Token); status != http.StatusNotFound {
		t.Errorf("DELETE a dismissed link: %d, want %d", status, http.StatusNotFound)
	}
	if keys := fake.keys(); len(keys) != 0 {
		t.Errorf("the bucket holds %q, want nothing", keys)
	}
}

func TestAShareCopyCopiesOnlyVideoThatFits(t *testing.T) {
	for name, row := range map[string]struct {
		stream probedStream
		want   bool
	}{
		"H.264 High, 1080p, 30 frames a second, 20 Mb/s": {probedStream{Codec: "h264", Profile: "High", PixelFormat: "yuv420p", Transfer: "bt709", Width: 1920, Height: 1080, AvgFrameRate: "30/1", BitRate: 20_000_000}, true},
		"HEVC":                        {probedStream{Codec: "hevc", Profile: "Main", PixelFormat: "yuv420p", Transfer: "bt709", Width: 1920, Height: 1080, AvgFrameRate: "30/1", BitRate: 20_000_000}, false},
		"H.264 High 4:4:4 Predictive": {probedStream{Codec: "h264", Profile: "High 4:4:4 Predictive", PixelFormat: "yuv420p", Transfer: "bt709", Width: 1920, Height: 1080, AvgFrameRate: "30/1", BitRate: 20_000_000}, false},
		"H.264 High 10 profile with 8-bit pixels":  {probedStream{Codec: "h264", Profile: "High 10", PixelFormat: "yuv420p", Transfer: "bt709", Width: 1920, Height: 1080, AvgFrameRate: "30/1", BitRate: 20_000_000}, true},
		"H.264 High 10 profile with 10-bit pixels": {probedStream{Codec: "h264", Profile: "High 10", PixelFormat: "yuv420p10le", Transfer: "bt709", Width: 1920, Height: 1080, AvgFrameRate: "30/1", BitRate: 20_000_000}, false},
		"HLG":                       {probedStream{Codec: "h264", Profile: "High", PixelFormat: "yuv420p", Transfer: "arib-std-b67", Width: 1920, Height: 1080, AvgFrameRate: "30/1", BitRate: 20_000_000}, false},
		"2560 wide":                 {probedStream{Codec: "h264", Profile: "High", PixelFormat: "yuv420p", Transfer: "bt709", Width: 2560, Height: 1080, AvgFrameRate: "30/1", BitRate: 20_000_000}, false},
		"1920 tall":                 {probedStream{Codec: "h264", Profile: "High", PixelFormat: "yuv420p", Transfer: "bt709", Width: 1080, Height: 1920, AvgFrameRate: "30/1", BitRate: 20_000_000}, false},
		"60 frames a second":        {probedStream{Codec: "h264", Profile: "High", PixelFormat: "yuv420p", Transfer: "bt709", Width: 1920, Height: 1080, AvgFrameRate: "60/1", BitRate: 20_000_000}, false},
		"one bit a second too many": {probedStream{Codec: "h264", Profile: "High", PixelFormat: "yuv420p", Transfer: "bt709", Width: 1920, Height: 1080, AvgFrameRate: "30/1", BitRate: 20_000_001}, false},
	} {
		if got := videoFits(row.stream); got != row.want {
			t.Errorf("%s: fits a Share copy as it is: %v, want %v", name, got, row.want)
		}
	}
}

func TestAShareCopyCopiesOnlyAudioThatFits(t *testing.T) {
	for name, row := range map[string]struct {
		stream probedStream
		want   bool
	}{
		"AAC LC, stereo, 48 kHz": {probedStream{Codec: "aac", Profile: "LC", Channels: 2, SampleRate: 48000}, true},
		"Opus":                   {probedStream{Codec: "opus", Channels: 2, SampleRate: 48000}, false},
		"HE-AAC":                 {probedStream{Codec: "aac", Profile: "HE-AAC", Channels: 2, SampleRate: 48000}, false},
		"5.1":                    {probedStream{Codec: "aac", Profile: "LC", Channels: 6, SampleRate: 48000}, false},
		"44.1 kHz":               {probedStream{Codec: "aac", Profile: "LC", Channels: 2, SampleRate: 44100}, false},
	} {
		if got := audioFits(row.stream); got != row.want {
			t.Errorf("%s: fits a Share copy as it is: %v, want %v", name, got, row.want)
		}
	}
}

func TestTheFiltersOfAShareCopyBringItTo1080pAt30FramesASecondInSDR(t *testing.T) {
	for name, row := range map[string]struct {
		stream probedStream
		want   string
	}{
		"1080p at 24 frames a second": {probedStream{Width: 1920, Height: 1080, AvgFrameRate: "24000/1001", Transfer: "bt709"},
			"format=nv12|vaapi,hwupload,scale_vaapi=w=1920:h=1080:mode=default:format=nv12"},
		"3840x1600, scaled by its width": {probedStream{Width: 3840, Height: 1600, AvgFrameRate: "24/1", Transfer: "bt709"},
			"format=nv12|vaapi,hwupload,scale_vaapi=w=1920:h=800:mode=default:format=nv12"},
		"2160x3840, scaled by its height to 607.5 wide": {probedStream{Width: 2160, Height: 3840, AvgFrameRate: "30/1", Transfer: "bt709"},
			"format=nv12|vaapi,hwupload,scale_vaapi=w=606:h=1080:mode=default:format=nv12"},
		"1279x719": {probedStream{Width: 1279, Height: 719, AvgFrameRate: "25/1", Transfer: "bt709"},
			"format=nv12|vaapi,hwupload,scale_vaapi=w=1278:h=718:mode=default:format=nv12"},
		"60 frames a second": {probedStream{Width: 1920, Height: 1080, AvgFrameRate: "60/1", Transfer: "bt709"},
			"fps=30,format=nv12|vaapi,hwupload,scale_vaapi=w=1920:h=1080:mode=default:format=nv12"},
		"120 frames a second, halved twice": {probedStream{Width: 1280, Height: 720, AvgFrameRate: "120/1", Transfer: "bt709"},
			"fps=30,format=nv12|vaapi,hwupload,scale_vaapi=w=1280:h=720:mode=default:format=nv12"},
		"HDR10 4K": {probedStream{Width: 3840, Height: 2160, AvgFrameRate: "24000/1001", Transfer: "smpte2084"},
			"format=p010le|vaapi,hwupload,scale_vaapi=w=1920:h=1080:mode=default:format=p010,hwdownload,format=p010le," +
				"setparams=color_primaries=bt2020:colorspace=bt2020nc:color_trc=smpte2084,zscale=t=linear:npl=100,format=gbrpf32le," +
				"zscale=p=bt709,tonemap=hable:desat=0,zscale=t=bt709:m=bt709:r=tv,format=yuv420p,format=nv12,hwupload"},
		"HLG at 50 frames a second": {probedStream{Width: 1920, Height: 1080, AvgFrameRate: "50/1", Transfer: "arib-std-b67"},
			"fps=25,format=p010le|vaapi,hwupload,scale_vaapi=w=1920:h=1080:mode=default:format=p010,hwdownload,format=p010le," +
				"setparams=color_primaries=bt2020:colorspace=bt2020nc:color_trc=arib-std-b67,zscale=t=linear:npl=100,format=gbrpf32le," +
				"zscale=p=bt709,tonemap=hable:desat=0,zscale=t=bt709:m=bt709:r=tv,format=yuv420p,format=nv12,hwupload"},
	} {
		if got := shareVideoFilters(row.stream); got != row.want {
			t.Errorf("%s: a Share copy's filters are %q, want %q", name, got, row.want)
		}
	}
}

func TestALinkWaitingAtAStopGoesLiveAtStart(t *testing.T) {
	home, _ := newHome(t)
	fake := newFakeBucket(t, appData(home))
	momentToShare(t, home, "Rain on the window", "-ac", "2")
	fake.before("PUT", func(key string) {
		if strings.HasSuffix(key, ".jpg") {
			fake.refusing.Store(true)
		}
	})
	stopped := serve(t, home)
	postLink(t, stopped, "Rain on the window", `{"name":"Mum"}`)
	waitForLinks(t, stopped, "Rain on the window", func(listed []shownLink) bool { return listed[0].State == "waiting" })
	stopped.Close()
	fake.moveServer(t)
	unsent := fake.keys()

	fake.before("PUT", nil)
	fake.refusing.Store(false)
	if listed := waitForLive(t, serve(t, home), "Rain on the window", 1); listed[0].Name != "Mum" {
		t.Errorf("the links are %+v, want Mum's live", listed)
	}
	if keys := fake.keys(); len(unsent) != 1 || len(keys) != 3 || slices.Contains(keys, unsent[0]) {
		t.Errorf("the bucket held %q at the stop and holds %q now, want the video sent then removed, and a share copy, its poster and the record", unsent, keys)
	}
}

func TestAShareCopyNotSentIsMadeAgainOnlyAfterAWait(t *testing.T) {
	home, _ := newHome(t)
	fake := newFakeBucket(t, appData(home))
	momentToShare(t, home, "Rain on the window", "-ac", "2")
	var sends atomic.Int32
	fake.before("PUT", func(key string) {
		if strings.HasSuffix(key, ".mp4") && sends.Add(1) == 1 {
			fake.refusing.Store(true)
			time.AfterFunc(100*time.Millisecond, func() { fake.refusing.Store(false) })
		}
	})
	server := serve(t, home)
	postLink(t, server, "Rain on the window", `{}`)
	waitForLinks(t, server, "Rain on the window", func(listed []shownLink) bool { return listed[0].State == "waiting" })

	time.Sleep(3 * time.Second)
	if listed := linksOf(t, server, "Rain on the window"); sends.Load() != 1 || listed[0].State != "waiting" {
		t.Errorf("3 s after a share copy wasn't sent, with the bucket answering again, it was sent %d times and the links are %+v, want once and waiting", sends.Load(), listed)
	}
}

func TestARevokeIsFinalAndTheLastOneRemovesTheShareCopy(t *testing.T) {
	home, _ := newHome(t)
	fake := newFakeBucket(t, appData(home))
	momentToShare(t, home, "Rain on the window", "-ac", "2")
	server := serve(t, home)
	postLink(t, server, "Rain on the window", `{"name":"Mum"}`)
	waitForLive(t, server, "Rain on the window", 1)
	postLink(t, server, "Rain on the window", `{"name":"Dad"}`)
	listed := waitForLive(t, server, "Rain on the window", 2)
	dad, mum := listed[0], listed[1]
	fake.store("counts/"+mum.Token, readFile(t, "worker/examples/counts.json"))
	removing, release := make(chan struct{}), make(chan struct{})
	removingCounts, releaseCounts := make(chan struct{}), make(chan struct{})
	fake.before("DELETE", func(key string) {
		switch key {
		case "links/" + mum.Token:
			close(removing)
			<-release
		case "counts/" + mum.Token:
			close(removingCounts)
			<-releaseCounts
		}
	})

	if status, revoking := askLink(t, server, http.MethodPost, "Rain on the window", mum.Token+"/revoke"); status != http.StatusAccepted || revoking.State != "revoking" || revoking.Address != "" {
		t.Fatalf("POST a revoke: %d %+v, want %d and Mum's link revoking, with no address", status, revoking, http.StatusAccepted)
	}
	select {
	case <-removing:
	case <-time.After(time.Minute):
		t.Fatalf("after the revoke the bucket holds %q, never asked to remove Mum's record", fake.keys())
	}
	if listed := linksOf(t, server, "Rain on the window"); listed[1].State != "revoking" || fake.object("links/"+mum.Token).body == nil {
		t.Errorf("while its record is still in the bucket, the links are %+v, want Mum's revoking", listed)
	}
	close(release)
	select {
	case <-removingCounts:
	case <-time.After(time.Minute):
		t.Fatalf("after Mum's record went the bucket holds %q, never asked to remove her counts", fake.keys())
	}
	if listed := linksOf(t, server, "Rain on the window"); listed[1].State != "revoked" {
		t.Errorf("once its record is gone, the links are %+v, want Mum's revoked", listed)
	}
	close(releaseCounts)
	revoked := waitForLinks(t, server, "Rain on the window", func(listed []shownLink) bool { return len(listed) == 2 && listed[1].Counts != nil })[1]
	fake.before("DELETE", nil)

	if revoked.Ended == nil || time.Since(*revoked.Ended) > time.Minute || revoked.Address != "" || revoked.Name != "Mum" {
		t.Errorf("the revoked link is %+v, want Mum's, ended now, with no address", revoked)
	}
	counts := revoked.Counts
	if counts == nil || counts.Plays != 3 || counts.WatchedSeconds != 540 || counts.ListenedSeconds != 180 || counts.Loops != 7 ||
		counts.LastPlay == nil || !counts.LastPlay.Equal(time.Date(2026, 11, 24, 21, 14, 3, 0, time.UTC)) {
		t.Errorf("the revoked link's counts are %+v, want the example's", counts)
	}
	calls := fake.callsOn(mum.Token)
	if ending := calls[slices.Index(calls, "DELETE links/"+mum.Token):]; !slices.Equal(ending, []string{"DELETE links/" + mum.Token, "GET counts/" + mum.Token, "DELETE counts/" + mum.Token}) {
		t.Errorf("the bucket was asked %q for Mum's link once revoked, want its record removed, then its counts read, then removed", ending)
	}
	if keys := fake.keys(); len(keys) != 3 || !slices.Contains(keys, "links/"+dad.Token) {
		t.Errorf("the bucket holds %q, want the share copy, its poster and Dad's record", keys)
	}

	for _, ask := range []struct{ method, path string }{{http.MethodPost, mum.Token + "/revoke"}, {http.MethodDelete, mum.Token}} {
		if status, _ := askLink(t, server, ask.method, "Rain on the window", ask.path); status != http.StatusConflict {
			t.Errorf("%s %s on a revoked link: %d, want %d", ask.method, ask.path, status, http.StatusConflict)
		}
	}
	if status, _ := askLink(t, server, http.MethodPost, "Rain on the window", "abcdefghijklmnopqrstuvwxyz/revoke"); status != http.StatusNotFound {
		t.Errorf("POST a revoke of no link: %d, want %d", status, http.StatusNotFound)
	}

	askLink(t, server, http.MethodPost, "Rain on the window", dad.Token+"/revoke")
	listed = waitForLinks(t, server, "Rain on the window", func(listed []shownLink) bool { return len(listed) == 2 && listed[0].State == "revoked" })
	if listed[0].Counts != nil || listed[1].State != "revoked" {
		t.Errorf("the links are %+v, want both revoked, Dad's never played", listed)
	}
	eventually(t, "the bucket to empty with no live link", fake.emptied)
}

func TestTheLibraryListsEachMomentsLinksThatHaventEnded(t *testing.T) {
	home, _ := newHome(t)
	newFakeBucket(t, appData(home))
	momentToShare(t, home, "Rain on the window", "-ac", "2")
	momentToShare(t, home, "Snow", "-ac", "2", "-metadata", "creation_time=2026-02-03T04:05:06.000000Z")
	server := serve(t, home)
	postLink(t, server, "Rain on the window", `{"name":"Mum"}`)
	postLink(t, server, "Rain on the window", `{"name":"Dad"}`)
	dad := waitForLive(t, server, "Rain on the window", 2)[0]
	askLink(t, server, http.MethodPost, "Rain on the window", dad.Token+"/revoke")
	waitForLinks(t, server, "Rain on the window", func(listed []shownLink) bool { return listed[0].State == "revoked" })

	var library []libraryMoment
	readJSON(t, []byte(get(t, server.URL+"/api/moments", "application/json")), &library)
	for _, listed := range library {
		switch listed.Title {
		case "Rain on the window":
			if len(listed.Links) != 1 || listed.Links[0].Name != "Mum" || listed.Links[0].State != "live" {
				t.Errorf("Rain on the window lists the links %+v, want Mum's live one only", listed.Links)
			}
		case "Snow":
			if listed.Links != nil {
				t.Errorf("Snow, never shared, lists the links %+v, want none", listed.Links)
			}
		}
	}
}

func TestALinksNameAndExpiryChangeUntilItEnds(t *testing.T) {
	home, _ := newHome(t)
	fake := newFakeBucket(t, appData(home))
	momentToShare(t, home, "Rain on the window", "-ac", "2")
	server := serve(t, home)
	postLink(t, server, "Rain on the window", `{"name":"Mum","expiry":"7d"}`)
	live := waitForLive(t, server, "Rain on the window", 1)[0]

	if status, renamed := patchLink(t, server, "Rain on the window", live.Token, `{"name":" Mother "}`); status != http.StatusOK || renamed.Name != "Mother" || !renamed.Expires.Equal(*live.Expires) {
		t.Errorf("PATCH the name: %d %+v, want %d, named Mother, expiring as before", status, renamed, http.StatusOK)
	}
	if status, never := patchLink(t, server, "Rain on the window", live.Token, `{"expiry":"never"}`); status != http.StatusOK || never.Expires != nil || never.Name != "Mother" {
		t.Errorf("PATCH the expiry to never: %d %+v, want %d, Mother's, never expiring", status, never, http.StatusOK)
	}
	waitForRecord(t, fake, live.Token, func(record map[string]any) bool { return record["expires"] == nil })
	status, later := patchLink(t, server, "Rain on the window", live.Token, `{"expiry":"30d"}`)
	if status != http.StatusOK || later.Expires == nil || (time.Until(*later.Expires)-30*24*time.Hour).Abs() > time.Minute {
		t.Fatalf("PATCH the expiry to 30 days: %d %+v, want %d, expiring 30 days from now", status, later, http.StatusOK)
	}
	waitForRecord(t, fake, live.Token, func(record map[string]any) bool { return record["expires"] == later.Expires.Format(time.RFC3339) })
	if status, _ := patchLink(t, server, "Rain on the window", live.Token, `{"expiry":"1y"}`); status != http.StatusBadRequest {
		t.Errorf("PATCH the expiry to a year: %d, want %d", status, http.StatusBadRequest)
	}

	askLink(t, server, http.MethodPost, "Rain on the window", live.Token+"/revoke")
	waitForLinks(t, server, "Rain on the window", func(listed []shownLink) bool { return listed[0].State == "revoked" })
	for _, change := range []string{`{"name":"Dad"}`, `{"expiry":"7d"}`} {
		if status, _ := patchLink(t, server, "Rain on the window", live.Token, change); status != http.StatusConflict {
			t.Errorf("PATCH %s on a revoked link: %d, want %d", change, status, http.StatusConflict)
		}
	}
	if listed := linksOf(t, server, "Rain on the window"); listed[0].Name != "Mother" || listed[0].Expires == nil {
		t.Errorf("the revoked link is %+v, want it unchanged", listed[0])
	}
}

func TestALinkThatExpiredWhileStoppedIsClearedAtStart(t *testing.T) {
	home, _ := newHome(t)
	fake := newFakeBucket(t, appData(home))
	momentToShare(t, home, "Rain on the window", "-ac", "2")
	stopped := serve(t, home)
	postLink(t, stopped, "Rain on the window", `{"name":"Mum"}`)
	live := waitForLive(t, stopped, "Rain on the window", 1)[0]
	stopped.Close()
	fake.store("counts/"+live.Token, readFile(t, "worker/examples/counts.json"))
	file := filepath.Join(home, "Moments/.moments/share-links.json")
	var kept map[string]map[string]any
	readJSON(t, readFile(t, file), &kept)
	expired := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	for _, shared := range kept {
		shared["links"].([]any)[0].(map[string]any)["expires"] = expired
	}
	encoded, _ := json.Marshal(kept)
	if failure := os.WriteFile(file, encoded, 0o644); failure != nil {
		t.Fatal(failure)
	}

	fake.refusing.Store(true)
	unreached := serve(t, home)
	listed := linksOf(t, unreached, "Rain on the window")
	if listed[0].State != "expired" || listed[0].Ended == nil || !listed[0].Ended.Equal(expired) || listed[0].Address != "" {
		t.Errorf("with its record still in the bucket the links are %+v, want Mum's expired %v, with no address", listed, expired)
	}
	for _, change := range []string{`{"name":"Dad"}`, `{"expiry":"30d"}`} {
		if status, _ := patchLink(t, unreached, "Rain on the window", live.Token, change); status != http.StatusConflict {
			t.Errorf("PATCH %s on an expired link: %d, want %d", change, status, http.StatusConflict)
		}
	}
	if status, _ := askLink(t, unreached, http.MethodPost, "Rain on the window", live.Token+"/revoke"); status != http.StatusConflict {
		t.Errorf("POST a revoke of an expired link: %d, want %d", status, http.StatusConflict)
	}
	unreached.Close()
	fake.moveServer(t)

	fake.refusing.Store(false)
	listed = waitForLinks(t, serve(t, home), "Rain on the window", func(listed []shownLink) bool { return len(fake.keys()) == 0 })
	if listed[0].State != "expired" || !listed[0].Ended.Equal(expired) || listed[0].Counts == nil || listed[0].Counts.Plays != 3 {
		t.Errorf("once the bucket is empty the links are %+v, want Mum's expired %v with the example's counts", listed, expired)
	}
}

func TestSharingGoesThroughOnceTheBucketAnswersAgain(t *testing.T) {
	home, _ := newHome(t)
	fake := newFakeBucket(t, appData(home))
	momentToShare(t, home, "Rain on the window", "-ac", "2")
	stopped := serve(t, home)
	postLink(t, stopped, "Rain on the window", `{"name":"Mum"}`)
	mum := waitForLive(t, stopped, "Rain on the window", 1)[0]

	fake.refusing.Store(true)
	postLink(t, stopped, "Rain on the window", `{"name":"Dad"}`)
	if status, revoking := askLink(t, stopped, http.MethodPost, "Rain on the window", mum.Token+"/revoke"); status != http.StatusAccepted || revoking.State != "revoking" {
		t.Fatalf("POST a revoke with the bucket refusing: %d %+v, want %d and Mum's link revoking", status, revoking, http.StatusAccepted)
	}
	waiting := func(listed []shownLink) bool {
		return len(listed) == 2 && listed[0].State == "waiting" && listed[0].Address == "" && listed[1].State == "revoking"
	}
	waitForLinks(t, stopped, "Rain on the window", waiting)
	stopped.Close()
	fake.moveServer(t)

	server := serve(t, home)
	waitForLinks(t, server, "Rain on the window", waiting)
	if fake.object("links/"+mum.Token).body == nil {
		t.Errorf("with the bucket refusing it holds %q, want Mum's record still there", fake.keys())
	}
	fake.refusing.Store(false)
	listed := waitForLinks(t, server, "Rain on the window", func(listed []shownLink) bool {
		return len(listed) == 2 && listed[0].State == "live" && listed[1].State == "revoked"
	})
	if keys := fake.keys(); len(keys) != 3 || !slices.Contains(keys, "links/"+listed[0].Token) || slices.Contains(keys, "links/"+mum.Token) {
		t.Errorf("once the bucket answers it holds %q, want the share copy, its poster and Dad's record", keys)
	}
}

func TestAnEmptiedBucketIsFilledAgainOnTheHourlyPass(t *testing.T) {
	hourly := checkInterval
	checkInterval = 100 * time.Millisecond
	t.Cleanup(func() { checkInterval = hourly })
	home, _ := newHome(t)
	fake := newFakeBucket(t, appData(home))
	momentToShare(t, home, "Rain on the window", "-ac", "2")
	server := serve(t, home)
	postLink(t, server, "Rain on the window", `{"name":"Mum"}`)
	waitForLive(t, server, "Rain on the window", 1)
	postLink(t, server, "Rain on the window", `{"name":"Dad"}`)
	listed := waitForLive(t, server, "Rain on the window", 2)
	dad, mum := listed[0], listed[1]
	example := readFile(t, "worker/examples/counts.json")
	var leftBehind atomic.Bool
	fake.afterDelete = func(key string) {
		if key == "counts/"+dad.Token {
			fake.objects[key] = fakeObject{example, "application/json"}
			fake.afterDelete = nil
			leftBehind.Store(true)
		}
	}
	askLink(t, server, http.MethodPost, "Rain on the window", dad.Token+"/revoke")
	waitForLinks(t, server, "Rain on the window", func(listed []shownLink) bool {
		return listed[0].State == "revoked" && leftBehind.Load() && fake.object("counts/"+dad.Token).body == nil
	})

	fake.store("counts/"+mum.Token, example)
	waitForLinks(t, server, "Rain on the window", func(listed []shownLink) bool { return listed[1].Counts != nil })
	copies := slices.DeleteFunc(fake.keys(), func(key string) bool { return !strings.HasPrefix(key, "copies/") })
	var emptying sync.Once
	fake.before("HEAD", func(key string) {
		if key == "links/"+mum.Token {
			emptying.Do(fake.empty)
		}
	})
	keys := eventually(t, "the emptied bucket to hold a new share copy, its poster, and Mum's record and counts", func() ([]string, bool) {
		held := fake.keys()
		return held, len(held) == 4 && !slices.Contains(copies, held[0])
	})
	copyName := strings.TrimSuffix(strings.TrimPrefix(keys[0], "copies/"), ".jpg")
	if want := []string{"copies/" + copyName + ".jpg", "copies/" + copyName + ".mp4", "counts/" + mum.Token, "links/" + mum.Token}; !slices.Equal(keys, want) {
		t.Errorf("the bucket holds %q, want %q, the share copy made again under a new name", keys, want)
	}
	waitForRecord(t, fake, mum.Token, func(record map[string]any) bool {
		return record["copy"] == copyName && record["title"] == "Rain on the window"
	})
	var restored, kept linkCounts
	readJSON(t, fake.object("counts/"+mum.Token).body, &restored)
	readJSON(t, example, &kept)
	if countsJSON(&restored) != countsJSON(&kept) {
		t.Errorf("Mum's counts were put back as %s, want the example's %s", countsJSON(&restored), countsJSON(&kept))
	}
}

func TestCountsInTheBucketShowOnTheLinkAndOutliveTheMoment(t *testing.T) {
	home, _ := newHome(t)
	fake := newFakeBucket(t, appData(home))
	momentToShare(t, home, "Rain on the window", "-ac", "2")
	server := serve(t, home)
	postLink(t, server, "Rain on the window", `{"name":"Mum"}`)
	mum := waitForLive(t, server, "Rain on the window", 1)[0]
	if mum.Counts != nil {
		t.Errorf("with no counts in the bucket the link counts %+v, want none", mum.Counts)
	}

	fake.store("counts/"+mum.Token, readFile(t, "worker/examples/counts.json"))
	if counts := countsJSON(linksOf(t, server, "Rain on the window")[0].Counts); counts != `{"plays":3,"watchedSeconds":540,"listenedSeconds":180,"loops":7,"lastPlay":"2026-11-24T21:14:03Z"}` {
		t.Errorf("with the example's counts in the bucket the link counts %s, want the example's", counts)
	}
	later := `{"plays":4,"watchedSeconds":600.5,"listenedSeconds":180,"loops":9,"lastPlay":"2026-11-25T08:00:00Z"}`
	fake.store("counts/"+mum.Token, []byte(later))
	if counts := countsJSON(linksOf(t, server, "Rain on the window")[0].Counts); counts != later {
		t.Errorf("with later counts in the bucket the link counts %s, want %s", counts, later)
	}

	fake.refusing.Store(true)
	if counts := countsJSON(linksOf(t, server, "Rain on the window")[0].Counts); counts != later {
		t.Errorf("with the bucket refusing the link counts %s, want the last fetched %s", counts, later)
	}
	fake.refusing.Store(false)

	final := `{"plays":5,"watchedSeconds":660,"listenedSeconds":200,"loops":10,"lastPlay":"2026-11-25T09:30:00Z"}`
	fake.store("counts/"+mum.Token, []byte(final))
	askLink(t, server, http.MethodPost, "Rain on the window", mum.Token+"/revoke")
	waitForLinks(t, server, "Rain on the window", func(listed []shownLink) bool {
		return listed[0].State == "revoked" && countsJSON(listed[0].Counts) == final
	})
	if statusCode, answer := askDelete(t, server, "Rain on the window"); statusCode != http.StatusNoContent {
		t.Fatalf("DELETE the Moment: %d %s", statusCode, answer)
	}
	var kept map[string]keptSharedMoment
	readJSON(t, readFile(t, filepath.Join(home, "Moments/.moments/share-links.json")), &kept)
	if len(kept) != 1 {
		t.Fatalf("once the Moment is deleted the share links file holds %+v, want Mum's ended link", kept)
	}
	for _, shared := range kept {
		if counts := countsJSON(shared.Links[0].Counts); counts != final {
			t.Errorf("once the Moment is deleted Mum's link counts %s, want %s", counts, final)
		}
	}
}

func TestARenameReachesTheLiveLinksRecords(t *testing.T) {
	home, _ := newHome(t)
	fake := newFakeBucket(t, appData(home))
	momentToShare(t, home, "Rain on the window", "-ac", "2")
	server := serve(t, home)
	postLink(t, server, "Rain on the window", `{"name":"Mum"}`)
	waitForLive(t, server, "Rain on the window", 1)
	postLink(t, server, "Rain on the window", `{"name":"Dad"}`)
	listed := waitForLive(t, server, "Rain on the window", 2)

	if status, title := rename(t, server, "Rain on the window", "Rain at night"); status != http.StatusOK || title != "Rain at night" {
		t.Fatalf("PATCH the title: %d %q", status, title)
	}
	for _, link := range listed {
		waitForRecord(t, fake, link.Token, func(record map[string]any) bool { return record["title"] == "Rain at night" })
	}
}

func TestDeletingASharedMomentEndsItsLinksAtCloudflareFirst(t *testing.T) {
	home, _ := newHome(t)
	fake := newFakeBucket(t, appData(home))
	file := momentToShare(t, home, "Rain on the window", "-ac", "2")
	server := serve(t, home)
	postLink(t, server, "Rain on the window", `{"name":"Mum"}`)
	mum := waitForLive(t, server, "Rain on the window", 1)[0]

	fake.refusing.Store(true)
	askLink(t, server, http.MethodPost, "Rain on the window", mum.Token+"/revoke")
	status, answer := askDelete(t, server, "Rain on the window")
	if want := "Cloudflare can't be reached, so its share links would keep playing"; status != http.StatusServiceUnavailable || !strings.Contains(answer, want) {
		t.Errorf("DELETE a Moment whose link is still revoking, with the bucket refusing: %d %q, want %d and %q", status, answer, http.StatusServiceUnavailable, want)
	}
	if _, statError := os.Stat(file); statError != nil {
		t.Errorf("after a refused delete the Moment's file is %v, want it still there", statError)
	}
	fake.refusing.Store(false)
	waitForLinks(t, server, "Rain on the window", func(listed []shownLink) bool { return listed[0].State == "revoked" })

	postLink(t, server, "Rain on the window", `{"name":"Dad"}`)
	dad := waitForLinks(t, server, "Rain on the window", func(listed []shownLink) bool { return len(listed) == 2 && listed[0].State == "live" })[0]
	fake.refusing.Store(true)
	if status, _ := askDelete(t, server, "Rain on the window"); status != http.StatusServiceUnavailable {
		t.Errorf("DELETE a Moment with a live link, with the bucket refusing: %d, want %d", status, http.StatusServiceUnavailable)
	}
	if listed := linksOf(t, server, "Rain on the window"); listed[0].State != "live" || fake.object("links/"+dad.Token).body == nil {
		t.Errorf("after a refused delete the links are %+v, want Dad's still live", listed)
	}
	fake.refusing.Store(false)
	fake.store("counts/"+dad.Token, readFile(t, "worker/examples/counts.json"))
	statErrorAtRemoval := errors.New("Dad's record never removed")
	var removedOnce sync.Once
	fake.before("DELETE", func(key string) {
		if key == "links/"+dad.Token {
			removedOnce.Do(func() { _, statErrorAtRemoval = os.Stat(file) })
		}
	})
	if status, answer := askDelete(t, server, "Rain on the window"); status != http.StatusNoContent {
		t.Fatalf("DELETE the shared Moment: %d %q, want %d", status, answer, http.StatusNoContent)
	}
	if fake.object("links/"+dad.Token).body != nil || statErrorAtRemoval != nil {
		t.Errorf("once deleted the bucket holds %q, and the file was %v as Dad's record went, want the record removed while the file was there", fake.keys(), statErrorAtRemoval)
	}
	if _, statError := os.Stat(file); statError == nil {
		t.Error("once deleted the Moment's file is still there")
	}
	eventually(t, "the bucket to empty after the delete", fake.emptied)
	links := keptLinks(t, home)
	if len(links) != 2 || links[1].State != "revoked" || links[1].Ended == nil || countsJSON(links[1].Counts) != `{"plays":3,"watchedSeconds":540,"listenedSeconds":180,"loops":7,"lastPlay":"2026-11-24T21:14:03Z"}` {
		t.Errorf("after the delete the share-links file holds %+v, want Mum's and Dad's links ended, Dad's with the example's counts", links)
	}
}

func TestDeletingASharedMomentDropsALinkOnItsWay(t *testing.T) {
	home, _ := newHome(t)
	fake := newFakeBucket(t, appData(home))
	momentToShare(t, home, "Rain on the window", "-ac", "2")
	uploading, release := make(chan struct{}), make(chan struct{})
	fake.before("PUT", func(key string) {
		if strings.HasSuffix(key, ".mp4") {
			close(uploading)
			<-release
		}
	})
	server := serve(t, home)
	postLink(t, server, "Rain on the window", `{"name":"Mum"}`)
	select {
	case <-uploading:
	case <-time.After(time.Minute):
		t.Fatalf("after the link was made the bucket holds %q, never a share copy going up", fake.keys())
	}

	if status, answer := askDelete(t, server, "Rain on the window"); status != http.StatusNoContent {
		t.Fatalf("DELETE a Moment whose link is on its way: %d %q, want %d", status, answer, http.StatusNoContent)
	}
	if links := keptLinks(t, home); len(links) != 0 {
		t.Errorf("after the delete the share-links file holds %+v, want the link dropped", links)
	}
	posterRemoved := make(chan struct{})
	fake.afterDelete = func(key string) {
		if strings.HasSuffix(key, ".jpg") {
			close(posterRemoved)
			fake.afterDelete = nil
		}
	}
	close(release)
	select {
	case <-posterRemoved:
	case <-time.After(time.Minute):
		t.Fatalf("once the share copy went up the bucket holds %q, want it removed", fake.keys())
	}
	if keys := fake.keys(); len(keys) != 0 {
		t.Errorf("once the share copy was removed the bucket holds %q, want nothing", keys)
	}
}

func TestAShareCopyLeftUnsentIsRemovedOnceItsMomentIsDeleted(t *testing.T) {
	home, _ := newHome(t)
	fake := newFakeBucket(t, appData(home))
	momentToShare(t, home, "Rain on the window", "-ac", "2")
	fake.before("PUT", func(key string) {
		if strings.HasSuffix(key, ".jpg") {
			fake.refusing.Store(true)
		}
	})
	server := serve(t, home)
	postLink(t, server, "Rain on the window", `{"name":"Mum"}`)
	waitForLinks(t, server, "Rain on the window", func(listed []shownLink) bool { return listed[0].State == "waiting" })
	if keys := fake.keys(); len(keys) != 1 {
		t.Fatalf("with the poster refused the bucket holds %q, want the share copy's video alone", keys)
	}

	fake.refusing.Store(false)
	if status, answer := askDelete(t, server, "Rain on the window"); status != http.StatusNoContent {
		t.Fatalf("DELETE the Moment: %d %q, want %d", status, answer, http.StatusNoContent)
	}
	eventually(t, "the bucket to empty once the Moment is deleted", fake.emptied)
}

func TestAProgressReportOnceTheShareCopyIsDoneLeavesItUnqueued(t *testing.T) {
	sharing := &shares{making: map[string]copyProgress{}}
	sharing.reportProgress("2026-01-02T03:04:05.000000Z", "uploading")(40)
	if progress, queued := sharing.making["2026-01-02T03:04:05.000000Z"]; queued {
		t.Errorf("a report after the share copy was done left %+v in making, want the Moment not queued", progress)
	}
}

func TestASharedMomentGoneFromTheFolderHasItsLinksRevoked(t *testing.T) {
	hourly := checkInterval
	checkInterval = 100 * time.Millisecond
	t.Cleanup(func() { checkInterval = hourly })
	home, _ := newHome(t)
	fake := newFakeBucket(t, appData(home))
	file := momentToShare(t, home, "Rain on the window", "-ac", "2")
	server := serve(t, home)
	postLink(t, server, "Rain on the window", `{"name":"Mum"}`)
	mum := waitForLive(t, server, "Rain on the window", 1)[0]

	folder := filepath.Join(home, "Moments")
	if failure := os.Rename(folder, folder+".away"); failure != nil {
		t.Fatal(failure)
	}
	waitForPass(t, fake, mum.Token)
	if fake.object("links/"+mum.Token).body == nil {
		t.Error("with no Moments folder the link's record is gone, want it kept")
	}
	if failure := os.WriteFile(folder, nil, 0o644); failure != nil {
		t.Fatal(failure)
	}
	waitForPass(t, fake, mum.Token)
	if fake.object("links/"+mum.Token).body == nil {
		t.Error("with a Moments folder that can't be read the link's record is gone, want it kept")
	}
	if failure := os.Remove(folder); failure != nil {
		t.Fatal(failure)
	}
	if failure := os.Rename(folder+".away", folder); failure != nil {
		t.Fatal(failure)
	}

	if failure := os.Remove(file); failure != nil {
		t.Fatal(failure)
	}
	waitForPass(t, fake, mum.Token)
	if fake.object("links/"+mum.Token).body == nil {
		t.Error("with a file in the folder that can't be read the link's record is gone, want it kept")
	}
	if failure := os.Remove(filepath.Join(folder, "Tears of Steel (2012).mp4")); failure != nil {
		t.Fatal(failure)
	}
	eventually(t, "the bucket to empty with the Moment's file gone", fake.emptied)
	if links := keptLinks(t, home); len(links) != 1 || links[0].State != "revoked" || links[0].Ended == nil {
		t.Errorf("with the Moment's file gone the share-links file holds %+v, want Mum's link revoked", links)
	}
}

func TestALinkPlaysTheOldTrimUntilTheNewShareCopyIsUp(t *testing.T) {
	home, _ := newHome(t)
	fake := newFakeBucket(t, appData(home))
	momentToShare(t, home, "Rain on the window", "-ac", "2")
	server := serve(t, home)
	postLink(t, server, "Rain on the window", `{"name":"Mum"}`)
	mum := waitForLive(t, server, "Rain on the window", 1)[0]
	oldCopy := copyOf(t, fake, mum.Token)
	var sends atomic.Int32
	uploading, release := make(chan struct{}), make(chan struct{})
	fake.before("PUT", func(key string) {
		if strings.HasSuffix(key, ".mp4") && sends.Add(1) == 1 {
			close(uploading)
			<-release
		}
	})

	opens := retrimOf(t, server, "Rain on the window")
	if status, why := postRetrim(t, server, "Rain on the window", map[string]any{"path": opens.Path, "start": 0, "end": 1}); status != http.StatusAccepted {
		t.Fatalf("POST the re-trim: %d %s", status, why)
	}
	select {
	case <-uploading:
	case <-time.After(time.Minute):
		t.Fatalf("after the re-trim the bucket holds %q, never a new share copy going up", fake.keys())
	}
	if listed := linksOf(t, server, "Rain on the window"); listed[0].State != "live" || listed[0].Address != mum.Address || copyOf(t, fake, mum.Token) != oldCopy {
		t.Errorf("while the new share copy goes up the links are %+v playing %s, want Mum's live on the old one, %s", listed, copyOf(t, fake, mum.Token), oldCopy)
	}
	close(release)

	waitForRecord(t, fake, mum.Token, func(record map[string]any) bool { return record["copy"] != oldCopy })
	newCopy := copyOf(t, fake, mum.Token)
	keys := eventually(t, "the old share copy to go from the bucket after the switch", func() ([]string, bool) {
		held := fake.keys()
		return held, len(held) == 3
	})
	if want := []string{"copies/" + newCopy + ".jpg", "copies/" + newCopy + ".mp4", "links/" + mum.Token}; !slices.Equal(keys, want) {
		t.Errorf("after the switch the bucket holds %q, want %q", keys, want)
	}
	if length := parsed(t, probed(t, sharedCopy(t, fake), "v:0", "format=duration")); length > 1.5 {
		t.Errorf("the new share copy is %v s long, want the re-trim's 1 s", length)
	}
	if listed := linksOf(t, server, "Rain on the window"); listed[0].State != "live" {
		t.Errorf("after the switch the links are %+v, want Mum's live", listed)
	}
}

func TestAShareCopyThatFailsAfterARetrimKeepsTheOldTrimAndCanOnlyBeRetried(t *testing.T) {
	home, _ := newHome(t)
	fake := newFakeBucket(t, appData(home))
	momentToShare(t, home, "Rain on the window", "-ac", "2")
	clip(t, filepath.Join(home, "Videos/Clip.mkv"), "-t", "4", "-c:v", "libx264", "-r", "60", "-c:a", "aac")
	server := serve(t, home)
	postLink(t, server, "Rain on the window", `{"name":"Mum"}`)
	mum := waitForLive(t, server, "Rain on the window", 1)[0]
	before, oldCopy := fake.keys(), copyOf(t, fake, mum.Token)

	if status, why := postRetrim(t, server, "Rain on the window", map[string]any{"path": "Videos/Clip.mkv", "start": 0, "end": 1}); status != http.StatusAccepted {
		t.Fatalf("POST a re-trim onto video that needs the GPU: %d %s", status, why)
	}
	stale := func(listed []shownLink) bool { return listed[0].State == "stale" }
	failed := waitForLinks(t, server, "Rain on the window", stale)[0]
	if want := "Error parsing global options: Invalid argument"; failed.Error != want || failed.Address != mum.Address {
		t.Errorf("the link is %+v, want Mum's still at its address, saying %q", failed, want)
	}
	if keys := fake.keys(); !slices.Equal(keys, before) || copyOf(t, fake, mum.Token) != oldCopy {
		t.Errorf("after the failed share copy the bucket holds %q, Mum's record naming %s, want what it held, %q, naming %s", keys, copyOf(t, fake, mum.Token), before, oldCopy)
	}

	if status, _ := askLink(t, server, http.MethodDelete, "Rain on the window", mum.Token); status != http.StatusConflict {
		t.Errorf("DELETE a link still on the old trim: %d, want %d", status, http.StatusConflict)
	}
	var sends atomic.Int32
	fake.before("PUT", func(key string) {
		if strings.HasSuffix(key, ".mp4") {
			sends.Add(1)
		}
	})
	if status, retried := askLink(t, server, http.MethodPost, "Rain on the window", mum.Token+"/retry"); status != http.StatusAccepted || retried.State != "live" || retried.Name != "Mum" {
		t.Fatalf("POST a retry: %d %+v, want %d and Mum's link live", status, retried, http.StatusAccepted)
	}
	waitForLinks(t, server, "Rain on the window", stale)
	if keys := fake.keys(); !slices.Equal(keys, before) || sends.Load() != 0 {
		t.Errorf("after the retry failed too the bucket holds %q and got %d share copies, want what it held, %q, and none", keys, sends.Load(), before)
	}
}

func TestALinkMadeWhileARetrimIsPendingIsMadeFromTheNewFile(t *testing.T) {
	home, _ := newHome(t)
	fake := newFakeBucket(t, appData(home))
	momentToShare(t, home, "Rain on the window", "-ac", "2")
	server := serve(t, home)
	postLink(t, server, "Rain on the window", `{"name":"Mum"}`)
	mum := waitForLive(t, server, "Rain on the window", 1)[0]
	oldCopy := copyOf(t, fake, mum.Token)
	release := holdTheLine(t, home, fake, server)

	opens := retrimOf(t, server, "Rain on the window")
	if status, why := postRetrim(t, server, "Rain on the window", map[string]any{"path": opens.Path, "start": 0, "end": 1}); status != http.StatusAccepted {
		t.Fatalf("POST the re-trim: %d %s", status, why)
	}
	postLink(t, server, "Rain on the window", `{"name":"Dad"}`)
	waitForPokedPass(t, server, fake, "Rain on the window", mum)
	listed := linksOf(t, server, "Rain on the window")
	if listed[0].State != "preparing" || listed[1].State != "live" || fake.object("links/"+listed[0].Token).body != nil {
		t.Errorf("with the re-trim pending the links are %+v, want Dad's preparing with no record and Mum's live", listed)
	}
	release()

	listed = waitForLive(t, server, "Rain on the window", 2)
	newCopy := copyOf(t, fake, listed[0].Token)
	if newCopy == oldCopy || copyOf(t, fake, mum.Token) != newCopy {
		t.Errorf("Dad's record names %s and Mum's %s, want both the new share copy, not the old %s", newCopy, copyOf(t, fake, mum.Token), oldCopy)
	}
	if length := parsed(t, probed(t, sharedCopyNamed(t, fake, newCopy), "v:0", "format=duration")); length > 1.5 {
		t.Errorf("the share copy is %v s long, want the re-trim's 1 s", length)
	}
}

func TestARetrimWhileAFirstShareCopyIsPreparingDropsIt(t *testing.T) {
	home, _ := newHome(t)
	fake := newFakeBucket(t, appData(home))
	momentToShare(t, home, "Rain on the window", "-ac", "2")
	server := serve(t, home)
	release := holdTheLine(t, home, fake, server)

	postLink(t, server, "Rain on the window", `{"name":"Mum"}`)
	opens := retrimOf(t, server, "Rain on the window")
	if status, why := postRetrim(t, server, "Rain on the window", map[string]any{"path": opens.Path, "start": 0, "end": 1}); status != http.StatusAccepted {
		t.Fatalf("POST the re-trim: %d %s", status, why)
	}
	var sends atomic.Int32
	fake.before("PUT", func(key string) {
		if strings.HasSuffix(key, ".mp4") {
			sends.Add(1)
		}
	})
	release()

	mum := waitForLive(t, server, "Rain on the window", 1)[0]
	if sends.Load() != 1 {
		t.Errorf("%d share copies were sent for the Moment, want only the new file's", sends.Load())
	}
	if length := parsed(t, probed(t, sharedCopyNamed(t, fake, copyOf(t, fake, mum.Token)), "v:0", "format=duration")); length > 1.5 {
		t.Errorf("the share copy is %v s long, want the re-trim's 1 s", length)
	}
}

func holdTheLine(t *testing.T, home string, fake *fakeBucket, server *httptest.Server) (release func()) {
	t.Helper()
	ffmpeg(t, "-f", "lavfi", "-i", "testsrc2=size=320x240:rate=24", "-t", "2", "-c:v", "libx264", "-movflags", "+use_metadata_tags",
		"-metadata", "creation_time=2026-03-04T05:06:07.000000Z", "-metadata", "moments.source_name=Other", "-metadata", "moments.source_path=Videos/Other.mkv", filepath.Join(home, "Moments", "Quiet.mp4"))
	uploading, held := make(chan struct{}), make(chan struct{})
	var once sync.Once
	fake.before("PUT", func(key string) {
		if strings.HasSuffix(key, ".mp4") {
			once.Do(func() { close(uploading) })
			<-held
		}
	})
	postLink(t, server, "Quiet", `{}`)
	select {
	case <-uploading:
	case <-time.After(time.Minute):
		t.Fatal("the other Moment's share copy never went up")
	}
	return func() { close(held) }
}

func sharedCopyNamed(t *testing.T, fake *fakeBucket, name string) string {
	t.Helper()
	shareCopy := filepath.Join(t.TempDir(), "copy.mp4")
	if failure := os.WriteFile(shareCopy, fake.object("copies/"+name+".mp4").body, 0o644); failure != nil {
		t.Fatal(failure)
	}
	return shareCopy
}

func copyOf(t *testing.T, fake *fakeBucket, token string) string {
	t.Helper()
	var record linkRecord
	readJSON(t, fake.object("links/"+token).body, &record)
	return record.Copy
}

type shownLink struct {
	Token   string      `json:"token"`
	Name    string      `json:"name,omitempty"`
	Made    time.Time   `json:"made"`
	Expires *time.Time  `json:"expires"`
	State   string      `json:"state"`
	Percent int         `json:"percent,omitempty"`
	Error   string      `json:"error,omitempty"`
	Address string      `json:"address,omitempty"`
	Ended   *time.Time  `json:"ended,omitempty"`
	Counts  *linkCounts `json:"counts,omitempty"`
}

type keptLink struct {
	Token     string      `json:"token"`
	Name      string      `json:"name,omitempty"`
	Made      time.Time   `json:"made"`
	Expires   *time.Time  `json:"expires"`
	State     string      `json:"state"`
	Error     string      `json:"error,omitempty"`
	Ended     *time.Time  `json:"ended,omitempty"`
	Uncounted bool        `json:"uncounted,omitempty"`
	Counts    *linkCounts `json:"counts,omitempty"`
}

type linkCounts struct {
	Plays           int        `json:"plays"`
	WatchedSeconds  float64    `json:"watchedSeconds"`
	ListenedSeconds float64    `json:"listenedSeconds"`
	Loops           int        `json:"loops"`
	LastPlay        *time.Time `json:"lastPlay"`
}

type keptSharedMoment struct {
	Copy     string `json:"copy,omitempty"`
	Sending  string `json:"sending,omitempty"`
	Removing string `json:"removing,omitempty"`
	MadeFrom *struct {
		SizeBytes int64     `json:"sizeBytes"`
		Modified  time.Time `json:"modified"`
	} `json:"madeFrom,omitempty"`
	Failure     string     `json:"failure,omitempty"`
	MadeOnInode uint64     `json:"madeOnInode"`
	Links       []keptLink `json:"links"`
}

func keptLinks(t *testing.T, home string) []keptLink {
	t.Helper()
	var kept map[string]keptSharedMoment
	readJSON(t, readFile(t, filepath.Join(home, "Moments/.moments/share-links.json")), &kept)
	var links []keptLink
	for _, shared := range kept {
		links = append(links, shared.Links...)
	}
	return links
}

func countsJSON(counts *linkCounts) string {
	encoded, _ := json.Marshal(counts)
	return string(encoded)
}

func momentToShare(t *testing.T, home, title string, audio ...string) string {
	t.Helper()
	file := filepath.Join(home, "Moments", title+".mp4")
	clip(t, file, slices.Concat([]string{"-t", "2", "-c:v", "libx264", "-c:a", "aac", "-movflags", "+use_metadata_tags",
		"-metadata", "creation_time=2026-01-02T03:04:05.000000Z", "-metadata", "moments.source_name=Clip", "-metadata", "moments.source_path=Videos/Clip.mkv",
		"-metadata:s:a:0", "language=eng"}, audio)...)
	return file
}

func postLink(t *testing.T, server *httptest.Server, title, body string) (int, shownLink) {
	t.Helper()
	statusCode, answer := ask(t, server, http.MethodPost, "/api/moments/"+url.PathEscape(title)+"/links", body)
	var made shownLink
	readAnswer(t, statusCode, answer, &made)
	return statusCode, made
}

func linksOf(t *testing.T, server *httptest.Server, title string) []shownLink {
	t.Helper()
	var listed []shownLink
	readJSON(t, []byte(get(t, server.URL+"/api/moments/"+url.PathEscape(title)+"/links", "application/json")), &listed)
	return listed
}

func waitForLive(t *testing.T, server *httptest.Server, title string, count int) []shownLink {
	t.Helper()
	return eventually(t, fmt.Sprintf("%d links, all live", count), func() ([]shownLink, bool) {
		listed := linksOf(t, server, title)
		return listed, len(listed) == count && !slices.ContainsFunc(listed, func(link shownLink) bool { return link.State != "live" })
	})
}

func waitForLinks(t *testing.T, server *httptest.Server, title string, done func([]shownLink) bool) []shownLink {
	t.Helper()
	return eventually(t, "the links to be what the test waits for", func() ([]shownLink, bool) {
		listed := linksOf(t, server, title)
		return listed, done(listed)
	})
}

// Needs a short checkInterval and liveToken live: each check reads its counts before a pass, so the second read ends a pass begun after this call.
func waitForPass(t *testing.T, fake *fakeBucket, liveToken string) {
	t.Helper()
	call := "GET counts/" + liveToken
	after := fake.served(call) + 2
	eventually(t, "a share pass begun after the change to end", func() (int, bool) {
		served := fake.served(call)
		return served, served >= after
	})
}

// Each pass puts live's record once, so the third pass after a poke begins once a pass begun after this call has ended.
func waitForPokedPass(t *testing.T, server *httptest.Server, fake *fakeBucket, title string, live shownLink) {
	t.Helper()
	call := "PUT links/" + live.Token
	for range 3 {
		after := fake.served(call) + 1
		if statusCode, _ := patchLink(t, server, title, live.Token, fmt.Sprintf(`{"name":%q}`, live.Name)); statusCode != http.StatusOK {
			t.Fatalf("PATCH %s's link with its own name: %d", live.Name, statusCode)
		}
		eventually(t, "a share pass after the poke", func() (int, bool) {
			served := fake.served(call)
			return served, served >= after
		})
	}
}

func waitForRecord(t *testing.T, fake *fakeBucket, token string, done func(map[string]any) bool) {
	t.Helper()
	eventually(t, "the record to be what the test waits for", func() (string, bool) {
		var record map[string]any
		stored := fake.object("links/" + token).body
		return string(stored), json.Unmarshal(stored, &record) == nil && done(record)
	})
}

func patchLink(t *testing.T, server *httptest.Server, title, token, body string) (int, shownLink) {
	t.Helper()
	return sendLink(t, server, http.MethodPatch, title, token, body)
}

func askLink(t *testing.T, server *httptest.Server, method, title, path string) (int, shownLink) {
	t.Helper()
	return sendLink(t, server, method, title, path, "")
}

func sendLink(t *testing.T, server *httptest.Server, method, title, path, body string) (int, shownLink) {
	t.Helper()
	statusCode, answer := ask(t, server, method, "/api/moments/"+url.PathEscape(title)+"/links/"+path, body)
	var answered shownLink
	readAnswer(t, statusCode, answer, &answered)
	return statusCode, answered
}

func sharedCopy(t *testing.T, fake *fakeBucket) string {
	t.Helper()
	index := slices.IndexFunc(fake.keys(), func(key string) bool { return strings.HasSuffix(key, ".mp4") })
	if index < 0 {
		t.Fatalf("the bucket holds %q, want a share copy", fake.keys())
	}
	shareCopy := filepath.Join(t.TempDir(), "copy.mp4")
	if failure := os.WriteFile(shareCopy, fake.object(fake.keys()[index]).body, 0o644); failure != nil {
		t.Fatal(failure)
	}
	return shareCopy
}

func readJSON(t *testing.T, encoded []byte, into any) {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.DisallowUnknownFields()
	if failure := decoder.Decode(into); failure != nil {
		t.Fatalf("%v in %s", failure, encoded)
	}
}

func readAnswer(t *testing.T, statusCode int, answer string, into any) {
	t.Helper()
	if statusCode < http.StatusMultipleChoices && answer != "" {
		readJSON(t, []byte(answer), into)
	}
}
