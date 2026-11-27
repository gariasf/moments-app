package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"time"
)

type playReport struct {
	Moment          string  `json:"moment"`
	Started         string  `json:"started"`
	WatchedSeconds  float64 `json:"watched_s"`
	ListenedSeconds float64 `json:"listened_s"`
	Loops           int     `json:"loops"`
	Queue           bool    `json:"queue"`
	Title           string  `json:"title"`
	Source          string  `json:"source"`
	Device          string  `json:"device"`
}

var playsLog = filepath.Join("Moments", ".moments", "plays.jsonl")

const maxReportBytes = 4096

var devices = []string{"iPhone", "iPad", "Mac", "Windows", "Android", "other"}

func readReport(body io.Reader) (playReport, error) {
	var report playReport
	whole, readError := io.ReadAll(body)
	if readError != nil {
		return report, readError
	}
	var fields map[string]json.RawMessage
	if decodeError := json.Unmarshal(whole, &fields); decodeError != nil {
		return report, fmt.Errorf("the report isn't one JSON object: %w", decodeError)
	}
	if len(fields) != reflect.TypeFor[playReport]().NumField() {
		return report, errors.New("the report doesn't hold each of a Play's fields")
	}
	for name, value := range fields {
		if string(value) == "null" {
			return report, fmt.Errorf("%s is null", name)
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(whole))
	decoder.DisallowUnknownFields()
	if decodeError := decoder.Decode(&report); decodeError != nil {
		return report, fmt.Errorf("the report isn't a Play's: %w", decodeError)
	}
	identity, identityError := time.Parse(identityLayout, report.Moment)
	_, startedError := time.Parse(time.RFC3339Nano, report.Started)
	switch {
	case identityError != nil || identity.Format(identityLayout) != report.Moment:
		return report, errors.New("moment isn't a Moment's identity")
	case startedError != nil:
		return report, errors.New("started isn't an instant with its UTC offset")
	case report.WatchedSeconds < 0 || report.ListenedSeconds < 0 || report.Loops < 0:
		return report, errors.New("a Play's totals can't be negative")
	case report.Title == "":
		return report, errors.New("the report names no title")
	case !slices.Contains(devices, report.Device):
		return report, errors.New("device isn't a device kind the log names")
	}
	return report, nil
}

// Held while appending, so that two reports' lines never interleave.
var logging sync.Mutex

func logPlay(home *os.Root, report playReport) error {
	var line bytes.Buffer
	encoder := json.NewEncoder(&line)
	encoder.SetEscapeHTML(false)
	encoder.Encode(report) // only strings, finite numbers and a bool
	logging.Lock()
	defer logging.Unlock()
	if makeError := home.MkdirAll(filepath.Dir(playsLog), 0o755); makeError != nil {
		return makeError
	}
	file, openError := home.OpenFile(playsLog, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if openError != nil {
		return openError
	}
	_, writeError := file.Write(line.Bytes())
	return errors.Join(writeError, file.Close())
}
