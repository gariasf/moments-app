package main

import (
	"embed"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

//go:embed all:web/dist
var dist embed.FS

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, nil)))
	address := os.Getenv("MOMENTS_ADDR")
	if address == "" {
		address = ":8080"
	}
	home, failure := os.OpenRoot(os.Getenv("MOMENTS_HOME"))
	if failure != nil {
		slog.Error("can't open Home: set MOMENTS_HOME to its folder", "err", failure)
		os.Exit(1)
	}
	data := os.Getenv("MOMENTS_DATA")
	if info, statError := os.Stat(data); statError != nil || !info.IsDir() {
		slog.Error("can't find app data: set MOMENTS_DATA to its folder", "path", data)
		os.Exit(1)
	}
	handler, failure := newHandler(home, data)
	if failure != nil {
		slog.Error("can't pick up the Saves kept", "err", failure)
		os.Exit(1)
	}
	slog.Info("listening", "addr", address, "home", home.Name(), "data", data)
	failure = (&http.Server{Addr: address, Handler: handler, ReadHeaderTimeout: 10 * time.Second}).ListenAndServe()
	slog.Error("server stopped", "err", failure)
	os.Exit(1)
}

func newHandler(home *os.Root, data string) (http.Handler, error) {
	ui, _ := fs.Sub(dist, "web/dist")
	if makeError := os.MkdirAll(filepath.Join(data, "uploads"), 0o755); makeError != nil {
		return nil, makeError
	}
	removeHalfWritten(filepath.Join(data, "uploads"), ".uploading-")
	line, failure := newSaves(home, data)
	if failure != nil {
		return nil, failure
	}
	sharing, failure := newShares(home, data, line)
	if failure != nil {
		return nil, failure
	}
	line.replaced = sharing.poke
	line.start()
	server := &api{home: home, data: data, saves: line, sharing: sharing}
	routes := http.NewServeMux()
	routes.Handle("/", http.FileServerFS(ui))
	routes.HandleFunc("GET /api/sources", server.getSources)
	routes.HandleFunc("GET /api/source", server.getSource)
	routes.HandleFunc("GET /api/source/stream", server.getSourceStream)
	routes.HandleFunc("GET /api/source/thumbnail", server.getSourceThumbnail)
	routes.HandleFunc("GET /api/source/frames", server.getSourceFrames)
	routes.HandleFunc("POST /api/saves", server.postSaves)
	routes.HandleFunc("GET /api/saves", server.getSaves)
	routes.HandleFunc("POST /api/saves/{id}/retry", server.postSaveRetry)
	routes.HandleFunc("DELETE /api/saves/{id}", server.deleteSave)
	routes.HandleFunc("POST /api/uploads", server.postUploads)
	routes.HandleFunc("DELETE /api/sources", server.deleteSources)
	routes.HandleFunc("GET /api/moments", server.getMoments)
	routes.HandleFunc("GET /api/moments/{title}/retrim", server.getMomentRetrim)
	routes.HandleFunc("POST /api/moments/{title}/retrim", server.postMomentRetrim)
	routes.HandleFunc("GET /api/moments/{title}/poster", server.getMomentPoster)
	routes.HandleFunc("GET /api/moments/{title}/file", server.getMomentFile)
	routes.HandleFunc("PATCH /api/moments/{title}", server.patchMoment)
	routes.HandleFunc("DELETE /api/moments/{title}", server.deleteMoments)
	routes.HandleFunc("POST /api/plays", server.postPlays)
	routes.HandleFunc("GET /api/stats", server.getStats)
	routes.HandleFunc("GET /api/sharing", server.getSharing)
	routes.HandleFunc("POST /api/moments/{title}/links", server.postMomentLinks)
	routes.HandleFunc("GET /api/moments/{title}/links", server.getMomentLinks)
	routes.HandleFunc("POST /api/moments/{title}/links/{token}/retry", server.postMomentLinkRetry)
	routes.HandleFunc("PATCH /api/moments/{title}/links/{token}", server.patchMomentLink)
	routes.HandleFunc("POST /api/moments/{title}/links/{token}/revoke", server.postMomentLinkRevoke)
	routes.HandleFunc("DELETE /api/moments/{title}/links/{token}", server.deleteMomentLink)
	routes.HandleFunc("GET /api/mounts", server.getMounts)
	return http.NewCrossOriginProtection().Handler(routes), nil
}
