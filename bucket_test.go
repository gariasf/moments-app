package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSaysWhetherSharingIsSetUp(t *testing.T) {
	home, _ := newHome(t)
	data := appData(home)
	if page := strings.TrimSpace(get(t, serve(t, home).URL+"/api/sharing", "application/json")); page != `{"setUp":false}` {
		t.Errorf("without share.env: %s", page)
	}

	fake := newFakeBucket(t, data)
	page := get(t, serve(t, home).URL+"/api/sharing", "application/json")
	if strings.TrimSpace(page) != `{"setUp":true}` {
		t.Errorf("with share.env: %s", page)
	}
	if strings.Contains(page, fake.accessKeyID) || strings.Contains(page, fake.secret) {
		t.Errorf("the credential reached the page: %s", page)
	}
}

func TestPutsReadsChecksAndRemovesObjects(t *testing.T) {
	fake := newFakeBucket(t, t.TempDir())
	shareBucket := readTestBucket(t, fake)
	callContext := context.Background()

	video := bytes.Repeat([]byte("moment"), 100_000)
	var progressBytes []int64
	if failure := shareBucket.put(callContext, "copies/k7m2q4w6e3r5t7y2u4i6o3p5a7.mp4", bytes.NewReader(video), int64(len(video)), "video/mp4", func(sentBytes int64) {
		progressBytes = append(progressBytes, sentBytes)
	}); failure != nil {
		t.Fatal(failure)
	}
	stored := fake.object("copies/k7m2q4w6e3r5t7y2u4i6o3p5a7.mp4")
	if !bytes.Equal(stored.body, video) || stored.contentType != "video/mp4" {
		t.Errorf("stored %d bytes as %q, want %d as video/mp4", len(stored.body), stored.contentType, len(video))
	}
	if len(progressBytes) < 2 || progressBytes[len(progressBytes)-1] != int64(len(video)) {
		t.Errorf("progress %v, want several steps ending at %d", progressBytes, len(video))
	}

	record := []byte(`{"title":"Rain on the window"}`)
	if failure := shareBucket.put(callContext, "links/abc", bytes.NewReader(record), int64(len(record)), "application/json", nil); failure != nil {
		t.Fatal(failure)
	}
	if got, failure := shareBucket.get(callContext, "links/abc"); failure != nil || !bytes.Equal(got, record) {
		t.Errorf("get: %q, %v", got, failure)
	}
	if found, failure := shareBucket.has(callContext, "links/abc"); failure != nil || !found {
		t.Errorf("has a put object: %v, %v", found, failure)
	}

	if failure := shareBucket.remove(callContext, "links/abc"); failure != nil {
		t.Fatal(failure)
	}
	if found, failure := shareBucket.has(callContext, "links/abc"); failure != nil || found {
		t.Errorf("has a removed object: %v, %v", found, failure)
	}
	if _, failure := shareBucket.get(callContext, "links/abc"); !errors.Is(failure, fs.ErrNotExist) {
		t.Errorf("get of a removed object: %v, want fs.ErrNotExist", failure)
	}
	if failure := shareBucket.remove(callContext, "links/abc"); failure != nil {
		t.Errorf("removing what's gone: %v", failure)
	}
}

func TestRefusedWithTheWrongSecret(t *testing.T) {
	fake := newFakeBucket(t, t.TempDir())
	shareBucket := readTestBucket(t, fake)
	shareBucket.secret = "not-the-secret"
	callContext := context.Background()

	_, hasFailure := shareBucket.has(callContext, "links/abc")
	_, getFailure := shareBucket.get(callContext, "links/abc")
	failures := map[string]error{
		"put":    shareBucket.put(callContext, "links/abc", strings.NewReader("{}"), 2, "application/json", nil),
		"has":    hasFailure,
		"get":    getFailure,
		"remove": shareBucket.remove(callContext, "links/abc"),
	}
	for call, failure := range failures {
		if failure == nil {
			t.Errorf("%s with the wrong secret went through", call)
		} else if strings.Contains(failure.Error(), fake.accessKeyID) {
			t.Errorf("%s's error names the key: %v", call, failure)
		}
	}
	if fake.object("links/abc").body != nil {
		t.Error("the object was stored")
	}
}

func TestAnUnansweredShareCopyLetsTheSaveBehindItRun(t *testing.T) {
	minute := bucketAnswerTimeout
	bucketAnswerTimeout = 500 * time.Millisecond
	t.Cleanup(func() { bucketAnswerTimeout = minute })
	home, _ := newHome(t)
	fake := newFakeBucket(t, appData(home))
	momentToShare(t, home, "Rain on the window", "-ac", "2")
	clip(t, filepath.Join(home, "Videos/Clip.mkv"), "-t", "6", "-c:v", "libx264", "-bf", "0", "-g", "48", "-keyint_min", "48", "-sc_threshold", "0", "-c:a", "aac")
	sent := make(chan struct{})
	var sends atomic.Int32
	fake.before("PUT", func(key string) {
		if strings.HasSuffix(key, ".mp4") && sends.Add(1) == 1 {
			close(sent)
			<-t.Context().Done()
		}
	})
	server := serve(t, home)
	postLink(t, server, "Rain on the window", `{}`)
	select {
	case <-sent:
	case <-time.After(time.Minute):
		t.Fatalf("after the link was made the bucket holds %q, never a share copy sent", fake.keys())
	}

	postSave(t, server, map[string]any{"path": "Videos/Clip.mkv", "start": 2.5, "end": 3.5, "title": "Clip"})
	waitForSaves(t, server)
	if listed := linksOf(t, server, "Rain on the window"); listed[0].State != "waiting" {
		t.Errorf("once the Save behind it was made the links are %+v, want the unanswered share copy waiting to be sent again", listed)
	}
}

func TestSignsAsAWSDocuments(t *testing.T) {
	request := httptest.NewRequest("GET", "https://examplebucket.s3.amazonaws.com/test.txt", nil)
	request.Header.Set("Range", "bytes=0-9")
	request.Header.Set("X-Amz-Content-Sha256", "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855")
	request.Header.Set("X-Amz-Date", "20130524T000000Z")
	got := signature(request, []string{"host", "range", "x-amz-content-sha256", "x-amz-date"}, "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", "us-east-1")
	if want := "f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41"; got != want {
		t.Errorf("signature %s, want %s", got, want)
	}
}

func TestSetsAsideAnIncompleteCredential(t *testing.T) {
	data := t.TempDir()
	if failure := os.WriteFile(filepath.Join(data, "share.env"), []byte("SHARE_BUCKET=moments-share\nSHARE_R2_SECRET_ACCESS_KEY=hush\n"), 0o600); failure != nil {
		t.Fatal(failure)
	}
	shareBucket, failure := readBucket(data)
	if shareBucket != nil || failure == nil {
		t.Fatalf("readBucket: %v, %v; want an error", shareBucket, failure)
	}
	if strings.Contains(failure.Error(), "hush") {
		t.Errorf("the error holds the secret: %v", failure)
	}
	if !strings.Contains(failure.Error(), "SHARE_R2_ENDPOINT") {
		t.Errorf("the error doesn't name what's missing: %v", failure)
	}
}

func readTestBucket(t *testing.T, fake *fakeBucket) *bucket {
	t.Helper()
	shareBucket, failure := readBucket(fake.data)
	if failure != nil || shareBucket == nil {
		t.Fatalf("readBucket: %v, %v", shareBucket, failure)
	}
	return shareBucket
}

type fakeObject struct {
	body        []byte
	contentType string
}

type fakeBucket struct {
	data, accessKeyID, secret string
	mutex                     sync.Mutex
	objects                   map[string]fakeObject
	calls                     []string
	hooks                     map[string]func(key string)
	// afterDelete runs with mutex held.
	afterDelete func(key string)
	refusing    atomic.Bool
	server      *httptest.Server
}

func newFakeBucket(t *testing.T, data string) *fakeBucket {
	t.Helper()
	fake := &fakeBucket{data: data, accessKeyID: "FAKEKEYID0123456789", secret: "fake-secret-0123456789", objects: map[string]fakeObject{}, hooks: map[string]func(string){}}
	if failure := os.MkdirAll(data, 0o755); failure != nil {
		t.Fatal(failure)
	}
	fake.listen(t)
	return fake
}

func (fake *fakeBucket) before(method string, hook func(key string)) {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	fake.hooks[method] = hook
}

// A server stopped with Close keeps its share loop, so it must lose the bucket's address.
func (fake *fakeBucket) moveServer(t *testing.T) {
	t.Helper()
	fake.server.Close()
	fake.listen(t)
}

func (fake *fakeBucket) listen(t *testing.T) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		key, found := strings.CutPrefix(request.URL.Path, "/moments-share/")
		if !found || key == "" || request.URL.RawQuery != "" {
			t.Errorf("the bucket was asked %s %s", request.Method, request.URL)
			http.Error(writer, "not a call the app makes", http.StatusBadRequest)
			return
		}
		if !fake.signedBy(request) {
			http.Error(writer, "SignatureDoesNotMatch", http.StatusForbidden)
			return
		}
		body, failure := io.ReadAll(request.Body)
		if failure != nil {
			http.Error(writer, failure.Error(), http.StatusBadRequest)
			return
		}
		fake.mutex.Lock()
		hook := fake.hooks[request.Method]
		fake.mutex.Unlock()
		if hook != nil {
			returned := make(chan struct{})
			go func() {
				defer close(returned)
				hook(key)
			}()
			// A hook still holding its request when the test ends would keep the server from closing.
			select {
			case <-returned:
			case <-t.Context().Done():
			}
		}
		if fake.refusing.Load() {
			if connection, _, failure := http.NewResponseController(writer).Hijack(); failure == nil {
				connection.Close()
			}
			return
		}
		fake.mutex.Lock()
		defer fake.mutex.Unlock()
		fake.calls = append(fake.calls, request.Method+" "+key)
		object, stored := fake.objects[key]
		switch request.Method {
		case "PUT":
			fake.objects[key] = fakeObject{body, request.Header.Get("Content-Type")}
		case "GET", "HEAD":
			if !stored {
				http.Error(writer, "NoSuchKey", http.StatusNotFound)
				return
			}
			writer.Header().Set("Content-Type", object.contentType)
			writer.Write(object.body)
		case "DELETE":
			delete(fake.objects, key)
			if fake.afterDelete != nil {
				fake.afterDelete(key)
			}
			writer.WriteHeader(http.StatusNoContent)
		default:
			http.Error(writer, "not a call the app makes", http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(server.Close)
	fake.server = server
	credential := fmt.Sprintf("SHARE_R2_ENDPOINT='%s'\nSHARE_BUCKET='moments-share'\nSHARE_R2_ACCESS_KEY_ID=%s\nSHARE_R2_SECRET_ACCESS_KEY=\"%s\"\nSHARE_HOSTNAME=shared.example.com\nSHARE_WORKER=moments-share\n", server.URL, fake.accessKeyID, fake.secret)
	if failure := os.WriteFile(filepath.Join(fake.data, "share.env"), []byte(credential), 0o600); failure != nil {
		t.Fatal(failure)
	}
}

func (fake *fakeBucket) empty() {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	clear(fake.objects)
}

func (fake *fakeBucket) emptied() ([]string, bool) {
	keys := fake.keys()
	return keys, len(keys) == 0
}

var authorization = regexp.MustCompile(`^AWS4-HMAC-SHA256 Credential=([^/]+)/\d{8}/([^/]+)/s3/aws4_request, SignedHeaders=([a-z0-9;-]+), Signature=([0-9a-f]{64})$`)

func (fake *fakeBucket) signedBy(request *http.Request) bool {
	parts := authorization.FindStringSubmatch(request.Header.Get("Authorization"))
	if parts == nil || parts[1] != fake.accessKeyID {
		return false
	}
	return signature(request, strings.Split(parts[3], ";"), fake.secret, parts[2]) == parts[4]
}

func (fake *fakeBucket) object(key string) fakeObject {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	return fake.objects[key]
}

func (fake *fakeBucket) store(key string, body []byte) {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	fake.objects[key] = fakeObject{body, "application/json"}
}

func (fake *fakeBucket) callsOn(token string) []string {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	return slices.DeleteFunc(slices.Clone(fake.calls), func(call string) bool { return !strings.HasSuffix(call, "/"+token) })
}

func (fake *fakeBucket) served(call string) int {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	return len(slices.DeleteFunc(slices.Clone(fake.calls), func(served string) bool { return served != call }))
}

func (fake *fakeBucket) keys() []string {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	return slices.Sorted(maps.Keys(fake.objects))
}
