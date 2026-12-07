package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"syscall"
	"time"
)

func (server *api) getMoments(writer http.ResponseWriter, request *http.Request) {
	library, listError := listLibrary(request.Context(), server.home, server.data)
	if listError != nil {
		fail(writer, request, http.StatusInternalServerError, listError)
		return
	}
	type sharedMomentListing struct {
		moment
		Links []listedLink `json:"links,omitempty"`
	}
	shared := []sharedMomentListing{}
	for _, listed := range library {
		var links []listedLink
		if listed.Identity != "" {
			links = slices.DeleteFunc(server.sharing.links(listed.Identity), func(link listedLink) bool {
				return link.State == linkRevoked || link.State == linkExpired
			})
		}
		shared = append(shared, sharedMomentListing{listed, links})
	}
	writeJSON(writer, http.StatusOK, shared)
}

func (server *api) getMomentRetrim(writer http.ResponseWriter, request *http.Request) {
	listed, momentPath, findError := listedMoment(request.Context(), server.home, server.data, request.PathValue("title"))
	if findError != nil {
		fail(writer, request, refusalStatus(findError), findError)
		return
	}
	if listed.Identity == "" {
		http.Error(writer, errNotSaved.Error(), http.StatusConflict)
		return
	}
	writeJSON(writer, http.StatusOK, opensOn(request.Context(), server.home, server.data, listed, momentPath))
}

func (server *api) postMomentRetrim(writer http.ResponseWriter, request *http.Request) {
	var marks opening
	if decodeError := json.NewDecoder(http.MaxBytesReader(writer, request.Body, maxJSONBytes)).Decode(&marks); decodeError != nil {
		refuseJSON(writer, "the re-trim isn't JSON: ", decodeError)
		return
	}
	added, queueError := queueRetrim(request.Context(), server.home, server.data, server.saves, request.PathValue("title"), marks)
	if queueError != nil {
		fail(writer, request, refusalStatus(queueError), queueError)
		return
	}
	writeJSON(writer, http.StatusAccepted, added)
}

func (server *api) getMomentPoster(writer http.ResponseWriter, request *http.Request) {
	jpeg, posterError := momentPoster(request.Context(), server.home, server.data, request.PathValue("title"))
	if posterError != nil {
		fail(writer, request, refusalStatus(posterError), posterError)
		return
	}
	writer.Header().Set("Content-Type", "image/jpeg")
	writer.Write(jpeg)
}

func (server *api) getMomentFile(writer http.ResponseWriter, request *http.Request) {
	file, openError := openMoment(server.home, request.PathValue("title"))
	if openError != nil {
		http.Error(writer, openError.Error(), http.StatusNotFound)
		return
	}
	defer file.Close()
	info, statError := file.Stat()
	if statError != nil {
		fail(writer, request, http.StatusInternalServerError, statError)
		return
	}
	writer.Header().Set("Content-Type", "video/mp4")
	writer.Header().Set("Cache-Control", "no-cache")
	if request.URL.Query().Has("download") {
		writer.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": request.PathValue("title") + ".mp4"}))
	}
	http.ServeContent(writer, request, info.Name(), info.ModTime(), file)
}

func (server *api) patchMoment(writer http.ResponseWriter, request *http.Request) {
	var asked struct{ Title string }
	if decodeError := json.NewDecoder(http.MaxBytesReader(writer, request.Body, maxJSONBytes)).Decode(&asked); decodeError != nil {
		refuseJSON(writer, "the rename isn't JSON: ", decodeError)
		return
	}
	title, renameError := renameMoment(request.Context(), server.home, request.PathValue("title"), asked.Title)
	if renameError != nil {
		fail(writer, request, refusalStatus(renameError), renameError)
		return
	}
	server.sharing.poke()
	writeJSON(writer, http.StatusOK, moment{Title: title})
}

func (server *api) deleteMoments(writer http.ResponseWriter, request *http.Request) {
	if deleteError := deleteShared(request.Context(), server.home, server.data, server.saves, server.sharing, request.PathValue("title")); deleteError != nil {
		fail(writer, request, refusalStatus(deleteError), deleteError)
		return
	}
	writer.WriteHeader(http.StatusNoContent)
}

func (server *api) postPlays(writer http.ResponseWriter, request *http.Request) {
	report, readError := readReport(http.MaxBytesReader(writer, request.Body, maxReportBytes))
	var oversized *http.MaxBytesError
	switch {
	case errors.As(readError, &oversized):
		http.Error(writer, readError.Error(), http.StatusRequestEntityTooLarge)
		return
	case readError != nil:
		http.Error(writer, readError.Error(), http.StatusBadRequest)
		return
	}
	if logError := logPlay(server.home, report); logError != nil {
		slog.Error("can't log a Play", "moment", report.Moment, "err", logError)
		fail(writer, request, http.StatusInternalServerError, errors.New("the Play couldn't be logged"))
		return
	}
	writer.WriteHeader(http.StatusNoContent)
}

func (server *api) getStats(writer http.ResponseWriter, request *http.Request) {
	year, parseError := strconv.Atoi(request.URL.Query().Get("year"))
	if parseError != nil {
		http.Error(writer, "year isn't a year", http.StatusBadRequest)
		return
	}
	plays, readError := countedPlays(server.home)
	if readError != nil {
		fail(writer, request, http.StatusInternalServerError, readError)
		return
	}
	library, listError := listLibrary(request.Context(), server.home, server.data)
	if listError != nil {
		fail(writer, request, http.StatusInternalServerError, listError)
		return
	}
	writeJSON(writer, http.StatusOK, statsFor(plays, library, year, time.Now()))
}

func (server *api) getSharing(writer http.ResponseWriter, request *http.Request) {
	writeJSON(writer, http.StatusOK, map[string]bool{"setUp": server.sharing != nil})
}

func (server *api) getMounts(writer http.ResponseWriter, request *http.Request) {
	writeJSON(writer, http.StatusOK, mounts(server.home.Name()))
}

type mount struct {
	Path   string `json:"path"`
	Access string `json:"access"` // "read-only", "writable" or "missing"
	Want   string `json:"want"`   // "read-only" or "writable"
}

func mounts(home string) []mount {
	const writeAccess = 2
	checked := []mount{{Path: "", Want: "read-only"}, {Path: "Downloads/metube", Want: "writable"}, {Path: "Moments", Want: "writable"}}
	for index := range checked {
		switch accessError := syscall.Access(filepath.Join(home, checked[index].Path), writeAccess); {
		case accessError == nil:
			checked[index].Access = "writable"
		case errors.Is(accessError, fs.ErrNotExist):
			checked[index].Access = "missing"
		default:
			checked[index].Access = "read-only"
		}
	}
	return checked
}
