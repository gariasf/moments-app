package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if os.Getenv("MOMENTS_TEST_SERVER") != "" {
		main()
	}
	os.Exit(m.Run())
}

func TestServesUI(t *testing.T) {
	srv := serve(t, t.TempDir())

	page := get(t, srv.URL+"/", "text/html")
	if !strings.Contains(page, `<div id="root"></div>`) {
		t.Fatalf("page has no React root:\n%s", page)
	}
	script := regexp.MustCompile(`<script[^>]* src="(/assets/[^"]+\.js)"`).FindStringSubmatch(page)
	if script == nil {
		t.Fatalf("page loads no script:\n%s", page)
	}
	get(t, srv.URL+script[1], "javascript")
}

func TestSaysHowItFindsItsFolders(t *testing.T) {
	home, _ := newHome(t)
	srv := serve(t, home)

	want := `[{"path":"","access":"writable","want":"read-only"},` +
		`{"path":"Downloads/metube","access":"writable","want":"writable"},` +
		`{"path":"Moments","access":"writable","want":"writable"}]`
	if got := strings.TrimSpace(get(t, srv.URL+"/api/mounts", "application/json")); got != want {
		t.Errorf("mounts:\n got %s\nwant %s", got, want)
	}

	if err := os.RemoveAll(filepath.Join(home, "Moments")); err != nil {
		t.Fatal(err)
	}
	want = `[{"path":"","access":"writable","want":"read-only"},` +
		`{"path":"Downloads/metube","access":"writable","want":"writable"},` +
		`{"path":"Moments","access":"missing","want":"writable"}]`
	if got := strings.TrimSpace(get(t, srv.URL+"/api/mounts", "application/json")); got != want {
		t.Errorf("mounts without Moments:\n got %s\nwant %s", got, want)
	}
}

func TestAnswersAServerErrorForABodyThatCantBeJSON(t *testing.T) {
	recorder := httptest.NewRecorder()
	writeJSON(recorder, http.StatusOK, map[string]float64{"watchedSeconds": math.Inf(1)})
	if recorder.Code != http.StatusInternalServerError {
		t.Errorf("a body that can't be JSON answers %d, want %d", recorder.Code, http.StatusInternalServerError)
	}
}

func TestLogsAServerError(t *testing.T) {
	var logged bytes.Buffer
	defaultLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	t.Cleanup(func() { slog.SetDefault(defaultLogger) })

	fail(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/moments", nil), http.StatusInternalServerError, errors.New("the Library can't be listed"))
	want := `level=ERROR msg="request failed" method=GET path=/api/moments err="the Library can't be listed"`
	if !strings.Contains(logged.String(), want) {
		t.Errorf("the server logged %q, want %q", logged.String(), want)
	}
}

func TestAServerErrorAnswersFFmpegsLastLineAndLogsItWhole(t *testing.T) {
	var logged bytes.Buffer
	defaultLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	t.Cleanup(func() { slog.SetDefault(defaultLogger) })
	home, _ := newHome(t)
	server := serve(t, home)

	statusCode, answer := ask(t, server, http.MethodGet, "/api/source?"+url.Values{"path": {"Downloads/metube/Big Buck Bunny [aqz-KE-bpKQ].webm"}}.Encode(), "")
	refusedInput := "file:/dev/fd/3: Invalid data found when processing input"
	if statusCode != http.StatusInternalServerError || strings.TrimSpace(answer) != refusedInput {
		t.Errorf("probing a Source that isn't a video: %d %q, want 500 %q", statusCode, answer, refusedInput)
	}
	if want := `err="ffprobe: exit status 1:\n` + refusedInput + `"`; !strings.Contains(logged.String(), want) {
		t.Errorf("the server logged %q, want %q", logged.String(), want)
	}
}

func TestAServerErrorNamesNoPathAndARefusalKeepsItsText(t *testing.T) {
	var logged bytes.Buffer
	defaultLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	t.Cleanup(func() { slog.SetDefault(defaultLogger) })

	unrecorded := fmt.Errorf("the link couldn't be recorded: %w", &fs.PathError{Op: "mkdir", Path: "/home/Moments/.moments", Err: syscall.ENOTDIR})
	unwritten := errors.Join(
		&fs.PathError{Op: "write", Path: "/data/uploads/.uploading-1", Err: syscall.ENOSPC},
		&fs.PathError{Op: "close", Path: "/data/uploads/.uploading-1", Err: fs.ErrClosed},
	)
	for _, answered := range []struct {
		status  int
		failure error
		want    string
	}{
		{http.StatusInternalServerError, unrecorded, "the link couldn't be recorded: mkdir: not a directory"},
		{http.StatusInternalServerError, &os.LinkError{Op: "rename", Old: "/data/uploads/.uploading-1", New: "/data/uploads/Rain.mp4", Err: syscall.EACCES}, "rename: permission denied"},
		{http.StatusInternalServerError, unwritten, "write: no space left on device"},
		{http.StatusNotFound, unrecorded, unrecorded.Error()},
	} {
		recorder := httptest.NewRecorder()
		fail(recorder, httptest.NewRequest(http.MethodPost, "/api/moments/Rain/links", nil), answered.status, answered.failure)
		if got := strings.TrimSpace(recorder.Body.String()); got != answered.want {
			t.Errorf("a %d for %q answers %q, want %q", answered.status, answered.failure, got, answered.want)
		}
	}
	for _, whole := range []string{unrecorded.Error(), "rename /data/uploads/.uploading-1 /data/uploads/Rain.mp4: permission denied"} {
		if !strings.Contains(logged.String(), strconv.Quote(whole)) {
			t.Errorf("the server logged %q, want %q", logged.String(), whole)
		}
	}
}

func TestRefusesAPostFromAnotherSite(t *testing.T) {
	home := emptyLibrary(t)
	server := serve(t, home)

	for _, sent := range []struct {
		site string
		want int
	}{{"cross-site", http.StatusForbidden}, {"same-origin", http.StatusNoContent}} {
		request, failure := http.NewRequest(http.MethodPost, server.URL+"/api/plays", strings.NewReader(aReport))
		if failure != nil {
			t.Fatal(failure)
		}
		request.Header.Set("Sec-Fetch-Site", sent.site)
		response, failure := http.DefaultClient.Do(request)
		if failure != nil {
			t.Fatal(failure)
		}
		response.Body.Close()
		if response.StatusCode != sent.want {
			t.Errorf("a %s report of a Play answers %d, want %d", sent.site, response.StatusCode, sent.want)
		}
	}
	checkLog(t, home, []string{aReport})
}

func serve(t *testing.T, home string) *httptest.Server {
	t.Helper()
	root, err := os.OpenRoot(home)
	if err != nil {
		t.Fatal(err)
	}
	handler, err := newHandler(root, appData(home))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(func() {
		// A Save still on its way would write into the folders removed next.
		for wait := time.Now().Add(time.Minute); time.Now().Before(wait); time.Sleep(20 * time.Millisecond) {
			res, err := http.Get(srv.URL + "/api/saves")
			if err != nil {
				break
			}
			saves, _ := io.ReadAll(res.Body)
			res.Body.Close()
			if !strings.Contains(string(saves), `"waiting"`) && !strings.Contains(string(saves), `"saving"`) {
				break
			}
		}
		srv.Close()
		root.Close()
	})
	return srv
}

func appData(home string) string {
	return filepath.Join(home, "../data")
}

func ask(t *testing.T, server *httptest.Server, method, address, body string) (status int, answer string) {
	t.Helper()
	request, failure := http.NewRequest(method, server.URL+address, strings.NewReader(body))
	if failure != nil {
		t.Fatal(failure)
	}
	response, failure := http.DefaultClient.Do(request)
	if failure != nil {
		t.Fatal(failure)
	}
	defer response.Body.Close()
	read, failure := io.ReadAll(response.Body)
	if failure != nil {
		t.Fatal(failure)
	}
	return response.StatusCode, string(read)
}

func eventually[Value any](t *testing.T, what string, done func() (Value, bool)) Value {
	t.Helper()
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(20 * time.Millisecond) {
		read, finished := done()
		if finished {
			return read
		}
		if time.Now().After(deadline) {
			t.Fatalf("waited a minute for %s, last read %+v", what, read)
		}
	}
}

func get(t *testing.T, url, wantType string) string {
	t.Helper()
	res, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %s", url, res.Status)
	}
	if ct := res.Header.Get("Content-Type"); !strings.Contains(ct, wantType) {
		t.Fatalf("GET %s: Content-Type %q, want %s", url, ct, wantType)
	}
	return string(body)
}
