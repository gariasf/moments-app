package main

import (
	"cmp"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
)

func (server *api) getSources(writer http.ResponseWriter, request *http.Request) {
	query := request.URL.Query()
	listed, listError := listSources(server.home, server.data, query.Get("q"), query.Get("path"))
	if listError != nil {
		// Outside Home, hidden or missing alike, so nothing outside is confirmed to exist.
		http.Error(writer, listError.Error(), http.StatusNotFound)
		return
	}
	writeJSON(writer, http.StatusOK, listed)
}

func (server *api) getSource(writer http.ResponseWriter, request *http.Request) {
	opened, isSource := server.openSource(writer, request.URL.Query().Get("path"))
	if !isSource {
		return
	}
	defer opened.Close()
	probed, failure := probeSource(request.Context(), opened)
	if failure != nil {
		fail(writer, request, http.StatusInternalServerError, failure)
		return
	}
	writeJSON(writer, http.StatusOK, probed)
}

func (server *api) getSourceStream(writer http.ResponseWriter, request *http.Request) {
	query := request.URL.Query()
	from, isTime := secondsParam(writer, query, "from", "0")
	if !isTime {
		return
	}
	opened, isSource := server.openSource(writer, query.Get("path"))
	if !isSource {
		return
	}
	defer opened.Close()
	probed, failure := readSource(request.Context(), opened)
	if failure != nil {
		fail(writer, request, http.StatusInternalServerError, failure)
		return
	}
	if why := probed.cantPlay(); why != "" {
		http.Error(writer, "The Trimmer can't play this Source: "+why+".", http.StatusUnprocessableEntity)
		return
	}
	if audio := query.Get("audio"); audio != "" {
		track, failure := strconv.Atoi(audio)
		if failure != nil || track < 0 || track >= len(probed.tracks) {
			http.Error(writer, "audio isn't one of the Source's audio tracks", http.StatusBadRequest)
			return
		}
		probed.audio = &probed.tracks[track]
	}
	stream := &typedStream{ResponseWriter: writer}
	if failure := streamSource(request.Context(), opened, probed, from, stream); failure != nil {
		if !stream.sent {
			fail(writer, request, http.StatusInternalServerError, failure)
			return
		}
		slog.Error("stream failed", "path", query.Get("path"), "err", failure)
	}
}

func (server *api) getSourceThumbnail(writer http.ResponseWriter, request *http.Request) {
	query := request.URL.Query()
	at, isTime := secondsParam(writer, query, "at", "0")
	if !isTime {
		return
	}
	opened, isSource := server.openSource(writer, query.Get("path"))
	if !isSource {
		return
	}
	defer opened.Close()
	jpeg, failure := sourceThumbnail(request.Context(), server.data, opened, at)
	if failure != nil {
		fail(writer, request, http.StatusInternalServerError, failure)
		return
	}
	writer.Header().Set("Content-Type", "image/jpeg")
	writer.Write(jpeg)
}

func (server *api) getSourceFrames(writer http.ResponseWriter, request *http.Request) {
	query := request.URL.Query()
	at, isTime := secondsParam(writer, query, "at", "0")
	if !isTime {
		return
	}
	to, isTime := secondsParam(writer, query, "to", cmp.Or(query.Get("at"), "0"))
	if !isTime {
		return
	}
	opened, isSource := server.openSource(writer, query.Get("path"))
	if !isSource {
		return
	}
	defer opened.Close()
	found, failure := framesAround(request.Context(), opened, at, to)
	if failure != nil {
		fail(writer, request, http.StatusInternalServerError, failure)
		return
	}
	writeJSON(writer, http.StatusOK, found)
}

func (server *api) postUploads(writer http.ResponseWriter, request *http.Request) {
	name := request.URL.Query().Get("name")
	if !uploadable(name) {
		http.Error(writer, "Moments uploads only videos, under a file name", http.StatusBadRequest)
		return
	}
	uploaded, uploadError := receiveUpload(server.data, name, request.Body)
	if uploadError != nil {
		slog.Error("upload failed", "name", name, "err", uploadError)
		fail(writer, request, http.StatusInternalServerError, uploadError)
		return
	}
	writeJSON(writer, http.StatusCreated, uploaded)
}

func (server *api) deleteSources(writer http.ResponseWriter, request *http.Request) {
	if removeError := deleteSource(server.home, server.data, server.saves, request.URL.Query().Get("path")); removeError != nil {
		fail(writer, request, refusalStatus(removeError), removeError)
		return
	}
	writer.WriteHeader(http.StatusNoContent)
}

type typedStream struct {
	http.ResponseWriter
	start []byte
	sent  bool
}

func (stream *typedStream) Write(chunk []byte) (int, error) {
	if stream.sent {
		return stream.ResponseWriter.Write(chunk)
	}
	stream.start = append(stream.start, chunk...)
	if mp4Box(stream.start, "moov") == nil {
		return len(chunk), nil
	}
	codecList, failure := codecs(stream.start)
	if failure != nil {
		return 0, failure
	}
	stream.Header().Set("Content-Type", fmt.Sprintf(`video/mp4; codecs="%s"`, codecList))
	stream.sent = true
	_, failure = stream.ResponseWriter.Write(stream.start)
	return len(chunk), failure
}
