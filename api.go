package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
)

type api struct {
	home    *os.Root
	data    string
	saves   *saves
	sharing *shares
}

func (server *api) openSource(writer http.ResponseWriter, sourcePath string) (*os.File, bool) {
	opened, failure := sourceFile(server.home, server.data, sourcePath)
	if failure != nil {
		http.Error(writer, failure.Error(), http.StatusNotFound)
		return nil, false
	}
	return opened, true
}

func (server *api) sharedMomentOf(writer http.ResponseWriter, request *http.Request) (moment, bool) {
	if server.sharing == nil {
		http.Error(writer, "sharing isn't set up", http.StatusConflict)
		return moment{}, false
	}
	listed, _, findError := listedMoment(request.Context(), server.home, server.data, request.PathValue("title"))
	switch {
	case findError != nil:
		fail(writer, request, refusalStatus(findError), findError)
		return moment{}, false
	case listed.Identity == "":
		http.Error(writer, errNoIdentity.Error(), http.StatusConflict)
		return moment{}, false
	}
	return listed, true
}

func writeJSON(writer http.ResponseWriter, status int, body any) {
	var encoded bytes.Buffer
	if failure := json.NewEncoder(&encoded).Encode(body); failure != nil {
		slog.Error("can't answer JSON", "err", failure)
		http.Error(writer, failure.Error(), http.StatusInternalServerError)
		return
	}
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(status)
	writer.Write(encoded.Bytes())
}

const maxJSONBytes = 1 << 20

func refuseJSON(writer http.ResponseWriter, notJSON string, failure error) {
	if _, oversized := errors.AsType[*http.MaxBytesError](failure); oversized {
		http.Error(writer, failure.Error(), http.StatusRequestEntityTooLarge)
		return
	}
	http.Error(writer, notJSON+failure.Error(), http.StatusBadRequest)
}

func secondsParam(writer http.ResponseWriter, query url.Values, name, fallback string) (float64, bool) {
	seconds, failure := strconv.ParseFloat(cmp.Or(query.Get(name), fallback), 64)
	if failure != nil || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		http.Error(writer, name+" isn't a time in seconds", http.StatusBadRequest)
		return 0, false
	}
	return seconds, true
}

func refusalStatus(failure error) int {
	switch {
	case errors.Is(failure, fs.ErrNotExist), errors.Is(failure, errNoMoment), errors.Is(failure, errNoSave), errors.Is(failure, errNoLink):
		return http.StatusNotFound
	case errors.Is(failure, errNotFailed), errors.Is(failure, errLinkNotFailed), errors.Is(failure, errLinkEnded),
		errors.Is(failure, errLinkNotLive), errors.Is(failure, errNotSaved), errors.Is(failure, errOpensElsewhere),
		errors.Is(failure, errRetrimOnItsWay), errors.Is(failure, errHeldByRetrim), errors.Is(failure, errSourceNeeded),
		errors.Is(failure, errNoIdentity):
		return http.StatusConflict
	case errors.Is(failure, errNotMoved), errors.Is(failure, errEndsBeforeStart), errors.Is(failure, errOutsideMoment),
		errors.Is(failure, errSaveEndsBeforeStart), errors.Is(failure, errNotAudioTrack):
		return http.StatusBadRequest
	case errors.Is(failure, errNoVideo):
		return http.StatusUnprocessableEntity
	case errors.Is(failure, errNotDeletable):
		return http.StatusForbidden
	case errors.Is(failure, errSharedUnreached):
		return http.StatusServiceUnavailable
	}
	return http.StatusInternalServerError
}

// A Share link's record that can't be written answers 500, even when its folder is gone.
func linkRefusalStatus(failure error) int {
	if errors.Is(failure, fs.ErrNotExist) {
		return http.StatusInternalServerError
	}
	return refusalStatus(failure)
}

func fail(writer http.ResponseWriter, request *http.Request, status int, failure error) {
	text := failure.Error()
	if status >= http.StatusInternalServerError {
		slog.Error("request failed", "method", request.Method, "path", request.URL.Path, "err", failure)
		text = lastLine(failure)
		var pathError *fs.PathError
		var linkError *os.LinkError
		var withPath, withoutPath string
		switch {
		case errors.As(failure, &pathError):
			withPath, withoutPath = pathError.Error(), pathError.Op+": "+pathError.Err.Error()
		case errors.As(failure, &linkError):
			withPath, withoutPath = linkError.Error(), linkError.Op+": "+linkError.Err.Error()
		}
		if withPath != "" {
			if strings.Contains(text, withPath) {
				text = strings.Replace(text, withPath, withoutPath, 1)
			} else {
				text = withoutPath
			}
		}
	}
	http.Error(writer, text, status)
}
