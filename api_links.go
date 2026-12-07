package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"
)

func (server *api) postMomentLinks(writer http.ResponseWriter, request *http.Request) {
	listed, found := server.sharedMomentOf(writer, request)
	if !found {
		return
	}
	var asked struct{ Name, Expiry string }
	if decodeError := json.NewDecoder(http.MaxBytesReader(writer, request.Body, maxJSONBytes)).Decode(&asked); decodeError != nil && decodeError != io.EOF {
		refuseJSON(writer, "the link isn't JSON: ", decodeError)
		return
	}
	days, known := expiryDays[asked.Expiry]
	if !known {
		http.Error(writer, unknownExpiry, http.StatusBadRequest)
		return
	}
	made, addError := server.sharing.add(listed, asked.Name, days)
	if addError != nil {
		fail(writer, request, http.StatusInternalServerError, addError)
		return
	}
	writeJSON(writer, http.StatusAccepted, made)
}

func (server *api) getMomentLinks(writer http.ResponseWriter, request *http.Request) {
	listed, found := server.sharedMomentOf(writer, request)
	if !found {
		return
	}
	fetchContext, cancel := context.WithTimeout(request.Context(), 5*time.Second)
	server.sharing.fetchCounts(fetchContext, listed.Identity)
	cancel()
	writeJSON(writer, http.StatusOK, server.sharing.links(listed.Identity))
}

func (server *api) postMomentLinkRetry(writer http.ResponseWriter, request *http.Request) {
	listed, found := server.sharedMomentOf(writer, request)
	if !found {
		return
	}
	retried, retryError := server.sharing.retry(listed.Identity, request.PathValue("token"))
	if retryError != nil {
		fail(writer, request, linkRefusalStatus(retryError), retryError)
		return
	}
	writeJSON(writer, http.StatusAccepted, retried)
}

func (server *api) patchMomentLink(writer http.ResponseWriter, request *http.Request) {
	listed, found := server.sharedMomentOf(writer, request)
	if !found {
		return
	}
	var asked struct{ Name, Expiry *string }
	if decodeError := json.NewDecoder(http.MaxBytesReader(writer, request.Body, maxJSONBytes)).Decode(&asked); decodeError != nil {
		refuseJSON(writer, "the change isn't JSON: ", decodeError)
		return
	}
	var days *int
	if asked.Expiry != nil {
		askedDays, known := expiryDays[*asked.Expiry]
		if !known {
			http.Error(writer, unknownExpiry, http.StatusBadRequest)
			return
		}
		days = &askedDays
	}
	changed, changeError := server.sharing.change(listed.Identity, request.PathValue("token"), asked.Name, days)
	if changeError != nil {
		fail(writer, request, linkRefusalStatus(changeError), changeError)
		return
	}
	writeJSON(writer, http.StatusOK, changed)
}

func (server *api) postMomentLinkRevoke(writer http.ResponseWriter, request *http.Request) {
	listed, found := server.sharedMomentOf(writer, request)
	if !found {
		return
	}
	revoking, revokeError := server.sharing.revoke(listed.Identity, request.PathValue("token"))
	if revokeError != nil {
		fail(writer, request, linkRefusalStatus(revokeError), revokeError)
		return
	}
	writeJSON(writer, http.StatusAccepted, revoking)
}

func (server *api) deleteMomentLink(writer http.ResponseWriter, request *http.Request) {
	listed, found := server.sharedMomentOf(writer, request)
	if !found {
		return
	}
	if dismissError := server.sharing.dismiss(listed.Identity, request.PathValue("token")); dismissError != nil {
		fail(writer, request, linkRefusalStatus(dismissError), dismissError)
		return
	}
	writer.WriteHeader(http.StatusNoContent)
}

var expiryDays = map[string]int{"7d": 7, "": 30, "30d": 30, "never": 0}

const unknownExpiry = `expiry isn't "7d", "30d" or "never"`
