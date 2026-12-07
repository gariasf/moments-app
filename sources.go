package main

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

type listing struct {
	Folders []folder `json:"folders"`
	Videos  []video  `json:"videos"`
}

type folder struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type video struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	SizeBytes  int64  `json:"size"`
	SourceName string `json:"sourceName"`
	Deletable  bool   `json:"deletable,omitempty"`
}

// Must match videoExtensions in web/src/upload.ts. No .ts: in a Home it's TypeScript as often as video.
var videoExtensions = map[string]bool{
	".avi": true, ".m2ts": true, ".m4v": true, ".mkv": true, ".mov": true, ".mp4": true,
	".mpeg": true, ".mpg": true, ".mts": true, ".webm": true, ".wmv": true,
}

func isVideo(entry fs.DirEntry) bool {
	return entry.Type().IsRegular() && videoExtensions[strings.ToLower(path.Ext(entry.Name()))]
}

func hidden(entryPath string) bool {
	for _, shadowed := range []string{"Moments", "Uploads"} {
		if entryPath == shadowed || strings.HasPrefix(entryPath, shadowed+"/") {
			return true
		}
	}
	return entryPath != "." && strings.HasPrefix(entryPath, ".") || strings.Contains(entryPath, "/.")
}

// Its error names the folder as the page does, never the data folder's path on the server.
func openUploads(data string) (*os.Root, error) {
	uploads, openError := os.OpenRoot(filepath.Join(data, "uploads"))
	if pathError := (*fs.PathError)(nil); errors.As(openError, &pathError) {
		return nil, &fs.PathError{Op: pathError.Op, Path: "Uploads", Err: pathError.Err}
	}
	return uploads, openError
}

func sourceFile(home *os.Root, data, sourcePath string) (*os.File, error) {
	root, inside := home, sourcePath
	if inUploads, found := strings.CutPrefix(sourcePath, "Uploads/"); found {
		uploads, openError := openUploads(data)
		if openError != nil {
			return nil, openError
		}
		defer uploads.Close()
		root, inside = uploads, inUploads
	}
	ownFile := root == home && path.Dir(inside) == "Moments" && !strings.HasPrefix(path.Base(inside), ".") && strings.EqualFold(path.Ext(inside), ".mp4")
	if hidden(inside) && !ownFile {
		return nil, &fs.PathError{Op: "open", Path: sourcePath, Err: fs.ErrNotExist}
	}
	// Checked before opening, since opening a pipe would wait for a writer.
	info, statError := fs.Stat(root.FS(), inside)
	if statError != nil {
		return nil, statError
	}
	if !info.Mode().IsRegular() {
		return nil, &fs.PathError{Op: "open", Path: sourcePath, Err: fs.ErrNotExist}
	}
	return root.Open(inside)
}

func listUploads(data, query string) (listing, error) {
	uploads := os.DirFS(filepath.Join(data, "uploads"))
	var listed listing
	var listError error
	if strings.TrimSpace(query) != "" {
		listed = searchVideos(uploads, query)
	} else {
		listed, listError = listFolder(uploads, "")
	}
	listed.Folders = []folder{}
	for index := range listed.Videos {
		listed.Videos[index].Path = "Uploads/" + listed.Videos[index].Path
	}
	return listed, listError
}

func uploadable(name string) bool {
	return name == path.Base(name) && !strings.HasPrefix(name, ".") && videoExtensions[strings.ToLower(path.Ext(name))]
}

func receiveUpload(data, name string, body io.Reader) (video, error) {
	uploads := filepath.Join(data, "uploads")
	temporary, createError := os.CreateTemp(uploads, ".uploading-*")
	if createError != nil {
		return video{}, createError
	}
	defer os.Remove(temporary.Name())
	sizeBytes, copyError := io.Copy(temporary, body)
	if failure := errors.Join(copyError, temporary.Sync(), temporary.Close()); failure != nil {
		return video{}, failure
	}
	extension := path.Ext(name)
	placed, placeError := place(temporary.Name(), strings.TrimSuffix(name, extension), extension)
	if placeError != nil {
		return video{}, placeError
	}
	return video{Name: placed + extension, Path: "Uploads/" + placed + extension, SizeBytes: sizeBytes, SourceName: placed, Deletable: true}, nil
}

var errNotDeletable = errors.New("Moments deletes only the videos in Uploads and Downloads/metube")

func deletableFolder(home *os.Root, data, sourcePath string) (root *os.Root, inside string, failure error) {
	if sourcePath != path.Clean(sourcePath) || !videoExtensions[strings.ToLower(path.Ext(sourcePath))] {
		return nil, "", errNotDeletable
	}
	if inside, found := strings.CutPrefix(sourcePath, "Downloads/metube/"); found && !hidden(sourcePath) {
		if info, lstatError := home.Lstat("Downloads/metube"); lstatError == nil && !info.IsDir() {
			return nil, "", errNotDeletable
		}
		root, failure = home.OpenRoot("Downloads/metube")
		return root, inside, failure
	}
	if inside, found := strings.CutPrefix(sourcePath, "Uploads/"); found && !hidden(inside) {
		root, failure = openUploads(data)
		return root, inside, failure
	}
	return nil, "", errNotDeletable
}

func checkDeletable(home *os.Root, data, sourcePath string) (root *os.Root, inside string, info fs.FileInfo, failure error) {
	root, inside, failure = deletableFolder(home, data, sourcePath)
	if failure != nil {
		return nil, "", nil, failure
	}
	info, lstatError := root.Lstat(inside)
	switch {
	case errors.Is(lstatError, fs.ErrNotExist):
		failure = lstatError
	case lstatError != nil || !info.Mode().IsRegular():
		failure = errNotDeletable
	default:
		return root, inside, info, nil
	}
	root.Close()
	return nil, "", nil, failure
}

func deletable(home *os.Root, data, sourcePath string) bool {
	root, _, _, failure := checkDeletable(home, data, sourcePath)
	if failure == nil {
		root.Close()
	}
	return failure == nil
}

func deleteSource(home *os.Root, data string, line *saves, sourcePath string) error {
	root, inside, sourceInfo, checkError := checkDeletable(home, data, sourcePath)
	if checkError != nil {
		return checkError
	}
	defer root.Close()
	isSource := func(savePath string) bool {
		saved, statError := home.Stat(savePath)
		return path.Clean(savePath) == sourcePath || statError == nil && os.SameFile(sourceInfo, saved)
	}
	return line.unless(func(listed save) bool { return isSource(listed.Path) }, errSourceNeeded, func() error { return root.Remove(inside) })
}

func listSources(home *os.Root, data, search, folderPath string) (listing, error) {
	var listed listing
	var listError error
	switch {
	case strings.TrimSpace(search) != "":
		listed = searchVideos(home.FS(), search)
		uploaded, _ := listUploads(data, search)
		listed.Videos = append(listed.Videos, uploaded.Videos...)
	case folderPath == "Uploads":
		listed, listError = listUploads(data, "")
	default:
		listed, listError = listFolder(home.FS(), folderPath)
	}
	if listError != nil {
		return listing{}, listError
	}
	for index := range listed.Videos {
		listed.Videos[index].Deletable = deletable(home, data, listed.Videos[index].Path)
	}
	return listed, nil
}

func listFolder(home fs.FS, folderPath string) (listing, error) {
	if folderPath == "" {
		folderPath = "."
	}
	if hidden(folderPath) {
		return listing{}, &fs.PathError{Op: "open", Path: folderPath, Err: fs.ErrNotExist}
	}
	entries, readError := fs.ReadDir(home, folderPath)
	if readError != nil {
		return listing{}, readError
	}
	listed := listing{Folders: []folder{}, Videos: []video{}}
	for _, entry := range entries {
		entryPath := path.Join(folderPath, entry.Name())
		switch {
		case hidden(entryPath):
		case entry.IsDir():
			listed.Folders = append(listed.Folders, folder{entry.Name(), entryPath})
		case isVideo(entry):
			if info, infoError := entry.Info(); infoError == nil {
				listed.Videos = append(listed.Videos, video{Name: entry.Name(), Path: entryPath, SizeBytes: info.Size(), SourceName: sourceName(home, entryPath)})
			}
		}
	}
	return listed, nil
}

// ponytail: walks all of Home per search, about 1,400 files and folders on the Umbrel; an index if that grows a hundredfold.
func searchVideos(home fs.FS, query string) listing {
	words := strings.Fields(strings.ToLower(query))
	found := listing{Folders: []folder{}, Videos: []video{}}
	fs.WalkDir(home, ".", func(entryPath string, entry fs.DirEntry, walkError error) error {
		switch {
		case walkError != nil:
			return nil
		case hidden(entryPath) && entry.IsDir():
			return fs.SkipDir
		case hidden(entryPath) || !isVideo(entry):
			return nil
		}
		lower := strings.ToLower(entryPath)
		for _, word := range words {
			if !strings.Contains(lower, word) {
				return nil
			}
		}
		if info, infoError := entry.Info(); infoError == nil {
			found.Videos = append(found.Videos, video{Name: entry.Name(), Path: entryPath, SizeBytes: info.Size(), SourceName: sourceName(home, entryPath)})
		}
		return nil
	})
	return found
}

var (
	movieFolder   = regexp.MustCompile(`^.*?\(\d{4}\)`)
	sample        = regexp.MustCompile(`(?i)^sample-|[-_. ]sample\.[^.]+$`)
	seasonFolder  = regexp.MustCompile(`(?i)^(?:season ?|s)(\d+)$`)
	episodeCode   = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(s\d+ ?e\d+(?:e\d+)*)(?:[^a-z0-9]|$)`)
	creditless    = regexp.MustCompile(`(?:^|[^A-Za-z0-9])((?:NC)?(?:OP|ED)) ?(\d*)(?:[^A-Za-z0-9]|$)`)
	episodeNumber = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(?:ep|session)[ ._]?(\d+)(\.\d)?(?:[^a-z0-9]|$)`)
	number        = regexp.MustCompile(`\d+`)
)

func sourceName(home fs.FS, sourcePath string) string {
	folderPath, base := path.Dir(sourcePath), strings.TrimSuffix(path.Base(sourcePath), path.Ext(sourcePath))
	if season := seasonFolder.FindStringSubmatch(path.Base(folderPath)); season != nil {
		if code := episode(base, season[1]); code != "" {
			return path.Base(path.Dir(folderPath)) + " " + code
		}
	}
	if movie := movieFolder.FindString(path.Base(folderPath)); movie != "" && onlyVideo(home, sourcePath) {
		return movie
	}
	return base
}

func episode(base, season string) string {
	if matched := episodeCode.FindStringSubmatch(base); matched != nil {
		return twoDigits(strings.ToUpper(strings.ReplaceAll(matched[1], " ", "")))
	}
	if matched := creditless.FindStringSubmatch(base); matched != nil {
		return matched[1] + matched[2]
	}
	if matched := episodeNumber.FindStringSubmatch(base); matched != nil {
		return twoDigits("S"+season+"E"+matched[1]) + matched[2]
	}
	return ""
}

func twoDigits(code string) string {
	return number.ReplaceAllStringFunc(code, func(digits string) string {
		return strings.Repeat("0", max(0, 2-len(digits))) + digits
	})
}

// ponytail: reads the folder again for each video in a movie folder, 40 ms for a search listing every video in Home on the Umbrel; count each folder's videos once if listings slow down.
func onlyVideo(home fs.FS, sourcePath string) bool {
	if sample.MatchString(path.Base(sourcePath)) {
		return false
	}
	folderPath := path.Dir(sourcePath)
	entries, readError := fs.ReadDir(home, folderPath)
	if readError != nil {
		return false
	}
	count := 0
	for _, entry := range entries {
		if isVideo(entry) && !hidden(path.Join(folderPath, entry.Name())) && !sample.MatchString(entry.Name()) {
			count++
		}
	}
	return count == 1
}
