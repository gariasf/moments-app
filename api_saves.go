package main

import (
	"encoding/json"
	"net/http"
	"strconv"
)

func (server *api) postSaves(writer http.ResponseWriter, request *http.Request) {
	var asked askedSave
	if failure := json.NewDecoder(http.MaxBytesReader(writer, request.Body, maxJSONBytes)).Decode(&asked); failure != nil {
		refuseJSON(writer, "the Save isn't JSON: ", failure)
		return
	}
	planned, planError := planSave(request.Context(), server.home, server.data, asked)
	if planError != nil {
		fail(writer, request, refusalStatus(planError), planError)
		return
	}
	writeJSON(writer, http.StatusAccepted, server.saves.add(planned))
}

func (server *api) getSaves(writer http.ResponseWriter, request *http.Request) {
	writeJSON(writer, http.StatusOK, listedSaves(request.Context(), server.home, server.data, server.saves))
}

func (server *api) postSaveRetry(writer http.ResponseWriter, request *http.Request) {
	id, failure := strconv.Atoi(request.PathValue("id"))
	if failure != nil {
		http.Error(writer, failure.Error(), http.StatusBadRequest)
		return
	}
	retried, failure := server.saves.retry(id)
	if failure != nil {
		fail(writer, request, refusalStatus(failure), failure)
		return
	}
	writeJSON(writer, http.StatusOK, retried)
}

func (server *api) deleteSave(writer http.ResponseWriter, request *http.Request) {
	id, failure := strconv.Atoi(request.PathValue("id"))
	if failure != nil {
		http.Error(writer, failure.Error(), http.StatusBadRequest)
		return
	}
	if failure = server.saves.dismiss(id); failure != nil {
		fail(writer, request, refusalStatus(failure), failure)
		return
	}
	writer.WriteHeader(http.StatusNoContent)
}
