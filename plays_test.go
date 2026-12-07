package main

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const aReport = `{"moment":"2026-01-03T10:00:00.123456Z","started":"2026-11-21T23:59:30.250+01:00","watched_s":61.5,"listened_s":0,` +
	`"loops":2,"queue":false,"title":"Tom & Jerry · 0:12","source":"Tom & Jerry","device":"Mac"}`

func changed(from, to string) string { return strings.Replace(aReport, from, to, 1) }

func emptyLibrary(t *testing.T) string {
	t.Helper()
	home := filepath.Join(t.TempDir(), "home")
	if failure := os.MkdirAll(filepath.Join(home, "Moments"), 0o755); failure != nil {
		t.Fatal(failure)
	}
	return home
}

func TestAReportOfAPlayLandsInTheLog(t *testing.T) {
	home := emptyLibrary(t)
	logFolder := filepath.Join(home, "Moments/.moments")
	server := serve(t, home)

	if status := reportPlay(t, server, aReport); status != http.StatusNoContent {
		t.Fatalf("a report of a Play of a Moment the Library doesn't hold answers %d, want %d", status, http.StatusNoContent)
	}
	checkLog(t, home, []string{aReport})
	if logged := string(readFile(t, filepath.Join(logFolder, "plays.jsonl"))); !strings.Contains(logged, `"title":"Tom & Jerry · 0:12"`) {
		t.Errorf("the log holds %s, want the title as written", logged)
	}

	if failure := os.RemoveAll(logFolder); failure != nil {
		t.Fatal(failure)
	}
	reportPlay(t, server, aReport)
	checkLog(t, home, []string{aReport})

	reportPlay(t, server, changed(`"loops":2`, `"loops":3`))
	checkLog(t, home, []string{aReport, changed(`"loops":2`, `"loops":3`)})
	if got := names(t, logFolder); !slices.Equal(got, []string{"plays.jsonl"}) {
		t.Errorf(".moments holds %q, want the log alone", got)
	}
	checkLibrary(t, server, nil)
}

func TestAMalformedOrOversizedReportIsRefusedAndWritesNothing(t *testing.T) {
	home := emptyLibrary(t)
	server := serve(t, home)

	for why, report := range map[string]string{
		"not JSON":                   `{"moment":`,
		"an array":                   `[` + aReport + `]`,
		"two reports":                aReport + aReport,
		"a field missing":            changed(`,"device":"Mac"`, ``),
		"a field unknown":            changed(`"device":"Mac"`, `"device":"Mac","volume":1`),
		"a field null":               changed(`"queue":false`, `"queue":null`),
		"a field of the wrong type":  changed(`"queue":false`, `"queue":"no"`),
		"an identity to the second":  changed(`10:00:00.123456Z`, `10:00:00Z`),
		"an identity not in UTC":     changed(`10:00:00.123456Z`, `11:00:00.123456+01:00`),
		"a start without its offset": changed(`23:59:30.250+01:00`, `23:59:30.250`),
		"a start that isn't a time":  changed(`2026-11-21T23:59:30.250+01:00`, `tonight`),
		"negative seconds watched":   changed(`"watched_s":61.5`, `"watched_s":-1`),
		"negative seconds listened":  changed(`"listened_s":0`, `"listened_s":-0.5`),
		"negative Loops":             changed(`"loops":2`, `"loops":-1`),
		"part of a Loop":             changed(`"loops":2`, `"loops":1.5`),
		"no title":                   changed(`"title":"Tom & Jerry · 0:12"`, `"title":""`),
		"a device it doesn't name":   changed(`"device":"Mac"`, `"device":"Linux"`),
	} {
		if got := reportPlay(t, server, report); got != http.StatusBadRequest {
			t.Errorf("a report with %s answers %d, want %d", why, got, http.StatusBadRequest)
		}
	}
	oversized := changed(`"title":"Tom & Jerry · 0:12"`, `"title":"`+strings.Repeat("a", 4096)+`"`)
	if got := reportPlay(t, server, oversized); got != http.StatusRequestEntityTooLarge {
		t.Errorf("a report of more than 4 KB answers %d, want %d", got, http.StatusRequestEntityTooLarge)
	}
	if _, failure := os.Stat(filepath.Join(home, "Moments/.moments")); !os.IsNotExist(failure) {
		t.Errorf("refused reports left .moments behind (%v)", failure)
	}
}

func TestAReportThatCantBeWrittenIsLostWithAnError(t *testing.T) {
	home := emptyLibrary(t)
	if failure := os.WriteFile(filepath.Join(home, "Moments/.moments"), nil, 0o644); failure != nil {
		t.Fatal(failure)
	}
	var logged bytes.Buffer
	defaultLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	t.Cleanup(func() { slog.SetDefault(defaultLogger) })
	server := serve(t, home)

	if status := reportPlay(t, server, aReport); status != http.StatusInternalServerError {
		t.Errorf("a report that can't be written answers %d, want %d", status, http.StatusInternalServerError)
	}
	if !strings.Contains(logged.String(), "level=ERROR msg=\"can't log a Play\"") {
		t.Errorf("the server logged %q, want an error for the Play", logged.String())
	}
	checkLibrary(t, server, nil)

	if failure := os.Remove(filepath.Join(home, "Moments/.moments")); failure != nil {
		t.Fatal(failure)
	}
	reportPlay(t, server, aReport)
	checkLog(t, home, []string{aReport})
}

func reportPlay(t *testing.T, server *httptest.Server, report string) int {
	t.Helper()
	statusCode, _ := ask(t, server, http.MethodPost, "/api/plays", report)
	return statusCode
}

func checkLog(t *testing.T, home string, want []string) {
	t.Helper()
	lines := strings.SplitAfter(string(readFile(t, filepath.Join(home, "Moments/.moments/plays.jsonl"))), "\n")
	if lines[len(lines)-1] != "" || len(lines)-1 != len(want) {
		t.Fatalf("the log holds %q, want %d whole lines", lines, len(want))
	}
	for index, line := range lines[:len(want)] {
		var got, wanted map[string]any
		if failure := json.Unmarshal([]byte(line), &got); failure != nil {
			t.Fatalf("line %d of the log isn't JSON: %v", index+1, failure)
		}
		json.Unmarshal([]byte(want[index]), &wanted)
		if !reflect.DeepEqual(got, wanted) {
			t.Errorf("line %d of the log holds %v, want %v", index+1, got, wanted)
		}
	}
}
