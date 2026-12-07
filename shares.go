package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	shareLinksFile = filepath.Join("Moments", ".moments", "share-links.json")
	checkInterval  = time.Hour
)

type linkState string

const (
	linkPreparing linkState = "preparing"
	linkLive      linkState = "live"
	linkRevoking  linkState = "revoking"
	linkRevoked   linkState = "revoked"
	linkExpired   linkState = "expired"
	linkFailed    linkState = "failed"
)

// Shown for a link, never kept in share-links.json.
const (
	linkUploading linkState = "uploading"
	linkWaiting   linkState = "waiting"
	linkStale     linkState = "stale"
)

type shareLink struct {
	Token     string        `json:"token"`
	Name      string        `json:"name,omitempty"`
	Made      time.Time     `json:"made"`
	Expires   *time.Time    `json:"expires"`
	State     linkState     `json:"state"`
	Error     string        `json:"error,omitempty"`
	Ended     *time.Time    `json:"ended,omitempty"`
	Uncounted bool          `json:"uncounted,omitempty"`
	Counts    *viewerCounts `json:"counts,omitempty"`
}

type viewerCounts struct {
	Plays           int        `json:"plays"`
	WatchedSeconds  float64    `json:"watchedSeconds"`
	ListenedSeconds float64    `json:"listenedSeconds"`
	Loops           int        `json:"loops"`
	LastPlay        *time.Time `json:"lastPlay"`
}

func (link shareLink) expired(now time.Time) bool {
	return (link.State == linkLive || link.State == linkPreparing) && link.Expires != nil && !link.Expires.After(now)
}

func (link shareLink) playing() bool {
	return link.State == linkPreparing || link.State == linkLive || link.State == linkRevoking
}

func (link shareLink) ending(now time.Time) bool {
	return link.State == linkRevoking || link.State == linkRevoked || link.State == linkExpired || link.expired(now)
}

type sharedMoment struct {
	Copy        string      `json:"copy,omitempty"`
	Sending     string      `json:"sending,omitempty"`
	Removing    string      `json:"removing,omitempty"`
	MadeFrom    *madeFrom   `json:"madeFrom,omitempty"`
	Failure     string      `json:"failure,omitempty"`
	MadeOnInode uint64      `json:"madeOnInode"`
	Links       []shareLink `json:"links"`
}

type listedLink struct {
	Token   string        `json:"token"`
	Name    string        `json:"name,omitempty"`
	Made    time.Time     `json:"made"`
	Expires *time.Time    `json:"expires"`
	State   linkState     `json:"state"`
	Percent int           `json:"percent,omitempty"`
	Error   string        `json:"error,omitempty"`
	Address string        `json:"address,omitempty"`
	Ended   *time.Time    `json:"ended,omitempty"`
	Counts  *viewerCounts `json:"counts,omitempty"`
}

type copyProgress struct {
	state   linkState
	percent int
}

type shares struct {
	mutex       sync.Mutex
	passing     sync.Mutex
	home        *os.Root
	data        string
	shareBucket *bucket
	line        *saves
	moments     map[string]*sharedMoment
	making      map[string]copyProgress
	unsent      map[string]unsentCopy
	cleared     map[string]bool
	unreached   bool
	wake        chan struct{}
}

type unsentCopy struct {
	delay time.Duration
	after time.Time
}

// sharing.mutex is held.
func (sharing *shares) queueCopy(identity string, inode uint64) {
	sharing.making[identity] = copyProgress{state: linkPreparing}
	sharing.line.queue(func() { sharing.makeCopy(identity, inode) })
}

func (sharing *shares) noteReach(failure error) bool {
	sharing.mutex.Lock()
	defer sharing.mutex.Unlock()
	sharing.unreached = failure != nil && !errors.Is(failure, fs.ErrNotExist)
	return !sharing.unreached
}

var errNoIdentity = errors.New("not saved by Moments, so it can't be shared")

func newShares(home *os.Root, data string, line *saves) (*shares, error) {
	shareBucket, readError := readBucket(data)
	if readError != nil {
		slog.Error("sharing isn't set up", "err", readError)
	}
	if shareBucket == nil {
		return nil, nil
	}
	sharing := &shares{home: home, data: data, shareBucket: shareBucket, line: line, making: map[string]copyProgress{}, unsent: map[string]unsentCopy{}, cleared: map[string]bool{}, wake: make(chan struct{}, 1)}
	file := filepath.Join(home.Name(), shareLinksFile)
	kept, readError := os.ReadFile(file)
	switch {
	case errors.Is(readError, fs.ErrNotExist):
	case readError != nil:
		return nil, readError
	default:
		if decodeError := json.Unmarshal(kept, &sharing.moments); decodeError != nil {
			slog.Error("can't read the share links, so they're set aside", "file", file+".unreadable", "err", decodeError)
			sharing.moments = nil
			if renameError := os.Rename(file, file+".unreadable"); renameError != nil {
				return nil, renameError
			}
		}
	}
	if sharing.moments == nil {
		sharing.moments = map[string]*sharedMoment{}
	}
	maps.DeleteFunc(sharing.moments, func(_ string, shared *sharedMoment) bool { return shared == nil })
	removeHalfWritten(data, ".sharing-")
	go func() {
		checks := time.Tick(checkInterval)
		var retry <-chan time.Time
		delay := time.Second
		for {
			select {
			case <-sharing.wake:
			case <-retry:
			case <-checks:
				sharing.check()
			}
			if sharing.pass() {
				retry, delay = nil, time.Second
			} else {
				retry, delay = time.After(delay), min(2*delay, 5*time.Minute)
			}
		}
	}()
	sharing.poke()
	return sharing, nil
}

func (sharing *shares) poke() {
	if sharing == nil {
		return
	}
	select {
	case sharing.wake <- struct{}{}:
	default:
	}
}

// sharing.mutex is held.
func (sharing *shares) keep() error {
	encoded, _ := json.Marshal(sharing.moments)
	return writeWhole(filepath.Join(sharing.home.Name(), shareLinksFile), encoded)
}

// sharing.mutex is held.
func (sharing *shares) keepOrLog() {
	if keepError := sharing.keep(); keepError != nil {
		slog.Error("can't keep the share links", "err", keepError)
	}
}

func (sharing *shares) add(listed moment, name string, days int) (listedLink, error) {
	made := time.Now().UTC().Truncate(time.Second)
	link := shareLink{Token: strings.ToLower(rand.Text()), Name: strings.TrimSpace(name), Made: made, State: linkPreparing, Expires: expiryAfter(made, days)}
	sharing.mutex.Lock()
	defer sharing.mutex.Unlock()
	shared, found := sharing.moments[listed.Identity]
	if !found {
		shared = &sharedMoment{}
	}
	before := *shared
	shared.MadeOnInode, shared.Links = listed.inode, append(slices.Clone(shared.Links), link)
	sharing.moments[listed.Identity] = shared
	if keepError := sharing.keep(); keepError != nil {
		*shared = before
		if !found {
			delete(sharing.moments, listed.Identity)
		}
		return listedLink{}, fmt.Errorf("the link couldn't be recorded: %w", keepError)
	}
	sharing.poke()
	return sharing.listed(listed.Identity, link), nil
}

func (sharing *shares) links(identity string) []listedLink {
	if sharing == nil {
		return nil
	}
	sharing.mutex.Lock()
	defer sharing.mutex.Unlock()
	listed := []listedLink{}
	if shared, found := sharing.moments[identity]; found {
		for _, link := range slices.Backward(shared.Links) {
			listed = append(listed, sharing.listed(identity, link))
		}
	}
	return listed
}

var (
	errNoLink        = errors.New("no such share link")
	errLinkNotFailed = errors.New("the share link hasn't failed")
	errLinkEnded     = errors.New("the share link has ended")
	errLinkNotLive   = errors.New("the share link isn't live")
)

func (sharing *shares) retry(identity, token string) (listedLink, error) {
	var retried listedLink
	failure := sharing.changeLink(identity, token, func(shared *sharedMoment, index int) error {
		link := &shared.Links[index]
		switch {
		case link.State == linkFailed:
			link.State, link.Error = linkPreparing, ""
		case link.State != linkLive || shared.Failure == "":
			return errLinkNotFailed
		}
		shared.Failure = ""
		retried = sharing.listed(identity, *link)
		return nil
	})
	return retried, failure
}

func (sharing *shares) dismiss(identity, token string) error {
	return sharing.changeLink(identity, token, func(shared *sharedMoment, index int) error {
		if shared.Links[index].State != linkFailed {
			return errLinkNotFailed
		}
		shared.Links = slices.Delete(shared.Links, index, index+1)
		return nil
	})
}

func (sharing *shares) revoke(identity, token string) (listedLink, error) {
	var revoking listedLink
	failure := sharing.changeLink(identity, token, func(shared *sharedMoment, index int) error {
		link := &shared.Links[index]
		switch {
		case link.ending(time.Now()):
			return errLinkEnded
		case link.State != linkLive:
			return errLinkNotLive
		}
		link.State = linkRevoking
		revoking = sharing.listed(identity, *link)
		return nil
	})
	return revoking, failure
}

func (sharing *shares) change(identity, token string, name *string, days *int) (listedLink, error) {
	var changed listedLink
	failure := sharing.changeLink(identity, token, func(shared *sharedMoment, index int) error {
		link := &shared.Links[index]
		now := time.Now()
		switch {
		case link.ending(now):
			return errLinkEnded
		case days != nil && link.State != linkLive:
			return errLinkNotLive
		}
		if name != nil {
			link.Name = strings.TrimSpace(*name)
		}
		if days != nil {
			link.Expires = expiryAfter(now, *days)
		}
		changed = sharing.listed(identity, *link)
		return nil
	})
	return changed, failure
}

func expiryAfter(start time.Time, days int) *time.Time {
	if days == 0 {
		return nil
	}
	expires := start.UTC().Truncate(time.Second).Add(time.Duration(days) * 24 * time.Hour)
	return &expires
}

// sharing.mutex is held while change runs.
func (sharing *shares) changeLink(identity, token string, change func(shared *sharedMoment, index int) error) error {
	sharing.mutex.Lock()
	defer sharing.mutex.Unlock()
	shared, index := sharing.moments[identity], -1
	if shared != nil {
		index = slices.IndexFunc(shared.Links, func(link shareLink) bool { return link.Token == token })
	}
	if index < 0 {
		return errNoLink
	}
	before := *shared
	before.Links = slices.Clone(shared.Links)
	if refusal := change(shared, index); refusal != nil {
		return refusal
	}
	if keepError := sharing.keep(); keepError != nil {
		*shared = before
		return keepError
	}
	sharing.poke()
	return nil
}

// sharing.mutex is held.
func (sharing *shares) listed(identity string, link shareLink) listedLink {
	view := listedLink{Token: link.Token, Name: link.Name, Made: link.Made, Expires: link.Expires, State: link.State, Error: link.Error, Ended: link.Ended, Counts: link.Counts}
	progress, making := sharing.making[identity]
	_, unsent := sharing.unsent[identity]
	switch {
	case link.State == linkLive && sharing.moments[identity].Failure != "":
		view.State, view.Error = linkStale, sharing.moments[identity].Failure
	case link.State != linkPreparing:
	case making:
		view.State, view.Percent = progress.state, progress.percent
	case sharing.unreached || unsent:
		view.State = linkWaiting
	}
	if link.expired(time.Now()) {
		view.State, view.Ended = linkExpired, link.Expires
	}
	if view.State == linkLive || view.State == linkStale {
		view.Address = "https://" + sharing.shareBucket.hostname + "/" + link.Token
	}
	return view
}

type linkRecord struct {
	Title   string     `json:"title"`
	Expires *time.Time `json:"expires"`
	Copy    string     `json:"copy"`
}

type waitingLink struct {
	identity string
	inode    uint64
	token    string
	record   linkRecord
	counts   *viewerCounts
}

type endingLink struct{ identity, token string }

func (sharing *shares) pass() bool {
	sharing.passing.Lock()
	defer sharing.passing.Unlock()
	callContext, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	library, listError, wentThrough := sharing.endGone(callContext)
	retrimming := sharing.line.retrimming()
	now := time.Now()
	sharing.mutex.Lock()
	waiting, ending, unmade, sortedThrough := sharing.sortLinks(library, retrimming, now)
	unreached := sharing.unreached
	sharing.mutex.Unlock()
	wentThrough = sortedThrough && wentThrough
	if len(unmade) > 0 && unreached {
		if _, headError := sharing.shareBucket.has(callContext, "links/"+unmade[0].token); !sharing.noteReach(headError) {
			slog.Error("can't reach the share bucket", "err", headError)
			return false
		}
	}
	sharing.mutex.Lock()
	for _, link := range unmade {
		if _, queued := sharing.making[link.identity]; !queued {
			sharing.queueCopy(link.identity, link.inode)
		}
	}
	sharing.mutex.Unlock()
	for _, link := range ending {
		wentThrough = sharing.end(callContext, link.identity, link.token) && wentThrough
	}
	unpointed := map[string]bool{}
	if len(waiting) > 0 {
		if listError != nil {
			slog.Error("can't title share links", "err", listError)
			for _, pending := range waiting {
				unpointed[pending.identity] = true
			}
			wentThrough, waiting = false, nil
		}
		for _, pending := range waiting {
			listed, found := sharedFile(library, pending.identity, pending.inode)
			if !found {
				unpointed[pending.identity] = true
				continue
			}
			pending.record.Title = listed.Title
			if putError := sharing.putRecord(callContext, pending.token, pending.record, pending.counts); !sharing.noteReach(putError) {
				slog.Error("can't put a share link's record", "err", putError)
				wentThrough, unpointed[pending.identity] = false, true
				continue
			}
			sharing.updateLink(pending.identity, pending.token, func(link *shareLink) bool {
				if link.State != linkPreparing {
					return false
				}
				link.State = linkLive
				return true
			})
		}
	}
	return sharing.removeUnplayedCopies(callContext, unpointed) && wentThrough
}

// sharing.mutex is held.
func (sharing *shares) sortLinks(library []moment, retrimming map[string]bool, now time.Time) (waiting []waitingLink, ending []endingLink, unmade []waitingLink, wentThrough bool) {
	wentThrough = true
	for identity, shared := range sharing.moments {
		_, queued := sharing.making[identity]
		listed, found := sharedFile(library, identity, shared.MadeOnInode)
		changed := shared.MadeFrom != nil && found && !listed.stamp.matches(*shared.MadeFrom)
		current := shared.Copy != "" && !queued && !retrimming[identity] && !changed
		held := sharing.unsent[identity].after.After(now)
		live := slices.ContainsFunc(shared.Links, func(link shareLink) bool { return link.State == linkLive && !link.expired(now) })
		switch {
		case !changed || queued || shared.Failure != "" || !live:
		case held:
			wentThrough = false
		default:
			unmade = append(unmade, waitingLink{identity: identity, inode: shared.MadeOnInode, token: shared.Links[0].Token})
		}
		for _, link := range shared.Links {
			switch {
			case link.State == linkRevoking || link.expired(now) || link.Uncounted:
				ending = append(ending, endingLink{identity, link.Token})
			case link.State == linkLive || link.State == linkPreparing && current:
				waiting = append(waiting, waitingLink{identity, shared.MadeOnInode, link.Token, linkRecord{Expires: link.Expires, Copy: shared.Copy}, link.Counts})
			case link.State != linkPreparing || queued:
			case held:
				wentThrough = false
			default:
				unmade = append(unmade, waitingLink{identity: identity, inode: shared.MadeOnInode, token: link.Token})
			}
		}
	}
	return waiting, ending, unmade, wentThrough
}

var errSharedUnreached = errors.New("not deleted: Cloudflare can't be reached, so its share links would keep playing")

func (sharing *shares) endAll(callContext context.Context, identity string) error {
	if sharing == nil {
		return nil
	}
	sharing.passing.Lock()
	defer sharing.passing.Unlock()
	endingContext, cancel := context.WithTimeout(callContext, 30*time.Second)
	defer cancel()
	return sharing.endLinksOf(endingContext, identity)
}

func deleteShared(callContext context.Context, home *os.Root, data string, line *saves, sharing *shares, title string) error {
	library, listError := listLibrary(callContext, home, data)
	if listError != nil {
		return listError
	}
	index := slices.IndexFunc(library, func(listed moment) bool { return listed.Title == title })
	if index < 0 {
		return errNoMoment
	}
	held := holdsMoment(library, title)
	deleteError := line.unless(held, errHeldByRetrim, func() error { return nil })
	if deleteError == nil && library[index].Identity != "" {
		deleteError = sharing.endAll(callContext, library[index].Identity)
	}
	if deleteError == nil {
		deleteError = line.unless(held, errHeldByRetrim, func() error { return deleteMoment(home, data, library[index]) })
	}
	if deleteError == nil {
		sharing.poke()
	}
	return deleteError
}

// sharing.passing is held.
func (sharing *shares) endLinksOf(callContext context.Context, identity string) error {
	now := time.Now()
	var tokens []string
	sharing.mutex.Lock()
	if shared := sharing.moments[identity]; shared != nil {
		for _, link := range shared.Links {
			if !link.expired(now) && link.playing() {
				tokens = append(tokens, link.Token)
			}
		}
	}
	sharing.mutex.Unlock()
	if len(tokens) == 0 {
		return nil
	}
	for _, token := range tokens {
		if removeError := sharing.shareBucket.remove(callContext, "links/"+token); !sharing.noteReach(removeError) {
			slog.Error("can't remove a share link's record", "err", removeError)
			return errSharedUnreached
		}
	}
	sharing.mutex.Lock()
	defer sharing.mutex.Unlock()
	shared, ended := sharing.moments[identity], now.UTC().Truncate(time.Second)
	shared.Links = slices.DeleteFunc(shared.Links, func(link shareLink) bool {
		return link.State == linkPreparing && slices.Contains(tokens, link.Token)
	})
	for index := range shared.Links {
		if link := &shared.Links[index]; slices.Contains(tokens, link.Token) && (link.State == linkLive || link.State == linkRevoking) {
			link.State, link.Ended, link.Uncounted = linkRevoked, &ended, true
		}
	}
	sharing.keepOrLog()
	sharing.poke()
	return nil
}

// sharing.passing is held.
func (sharing *shares) endGone(callContext context.Context) (library []moment, listError error, wentThrough bool) {
	var identities []string
	sharing.mutex.Lock()
	for identity, kept := range sharing.moments {
		if slices.ContainsFunc(kept.Links, shareLink.playing) {
			identities = append(identities, identity)
		}
	}
	sharing.mutex.Unlock()
	if len(identities) == 0 {
		return nil, nil, true
	}
	// A Moment renamed during a listing is in it under neither name, so only one missing from two listings is gone.
	for range 2 {
		library, listError = listLibrary(callContext, sharing.home, sharing.data)
		unread := slices.ContainsFunc(library, func(listed moment) bool { return listed.unread })
		if _, statError := sharing.home.Stat("Moments"); listError != nil || statError != nil || unread {
			return library, listError, true
		}
		identities = slices.DeleteFunc(identities, func(identity string) bool {
			return slices.ContainsFunc(library, func(listed moment) bool { return listed.Identity == identity })
		})
		if len(identities) == 0 {
			return library, nil, true
		}
	}
	wentThrough = true
	for _, identity := range identities {
		wentThrough = sharing.endLinksOf(callContext, identity) == nil && wentThrough
	}
	return library, nil, wentThrough
}

// A missing record gets its counts back first, as the Worker counts only for a record.
func (sharing *shares) putRecord(callContext context.Context, token string, record linkRecord, counts *viewerCounts) error {
	present, headError := sharing.shareBucket.has(callContext, "links/"+token)
	if headError != nil {
		return headError
	}
	counted := false
	if !present && counts != nil {
		if counted, headError = sharing.shareBucket.has(callContext, "counts/"+token); headError != nil {
			return headError
		}
	}
	if !present && counts != nil && !counted {
		encoded, _ := json.Marshal(counts)
		if putError := sharing.shareBucket.put(callContext, "counts/"+token, bytes.NewReader(encoded), int64(len(encoded)), "application/json", nil); putError != nil {
			return putError
		}
	}
	encoded, _ := json.Marshal(record)
	return sharing.shareBucket.put(callContext, "links/"+token, bytes.NewReader(encoded), int64(len(encoded)), "application/json", nil)
}

func (sharing *shares) check() {
	type madeCopy struct {
		identity, name string
		inode          uint64
	}
	var copies []madeCopy
	var ended []string
	live := false
	now := time.Now()
	sharing.mutex.Lock()
	for identity, shared := range sharing.moments {
		playing := false
		for _, link := range shared.Links {
			switch {
			case link.State == linkLive && !link.expired(now):
				live, playing = true, true
			case (link.State == linkRevoked || link.State == linkExpired) && !link.Uncounted && !sharing.cleared[link.Token]:
				ended = append(ended, link.Token)
			}
		}
		if _, queued := sharing.making[identity]; playing && shared.Copy != "" && !queued {
			copies = append(copies, madeCopy{identity, shared.Copy, shared.MadeOnInode})
		}
	}
	sharing.mutex.Unlock()
	callContext, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	for _, token := range ended {
		if removeError := sharing.shareBucket.remove(callContext, "counts/"+token); !sharing.noteReach(removeError) {
			slog.Error("can't remove an ended share link's counts", "err", removeError)
			return
		}
		sharing.mutex.Lock()
		sharing.cleared[token] = true
		sharing.mutex.Unlock()
	}
	if !live {
		return
	}
	sharing.fetchCounts(callContext, "")
	for _, kept := range copies {
		for _, key := range []string{"copies/" + kept.name + ".mp4", "copies/" + kept.name + ".jpg"} {
			present, headError := sharing.shareBucket.has(callContext, key)
			if !sharing.noteReach(headError) {
				slog.Error("can't check a share copy", "err", headError)
				return
			}
			if !present {
				sharing.mutex.Lock()
				sharing.queueCopy(kept.identity, kept.inode)
				sharing.mutex.Unlock()
				break
			}
		}
	}
}

func (sharing *shares) end(callContext context.Context, identity, token string) bool {
	if removeError := sharing.shareBucket.remove(callContext, "links/"+token); !sharing.noteReach(removeError) {
		slog.Error("can't remove a share link's record", "err", removeError)
		return false
	}
	sharing.updateLink(identity, token, func(link *shareLink) bool {
		ended := time.Now().UTC().Truncate(time.Second)
		switch {
		case link.State == linkRevoking:
			link.State = linkRevoked
		case link.expired(time.Now()):
			link.State, ended = linkExpired, *link.Expires
		default:
			return false
		}
		link.Ended, link.Uncounted = &ended, true
		return true
	})
	counts, getError := sharing.readCounts(callContext, token)
	if !sharing.noteReach(getError) {
		slog.Error("can't read a share link's counts", "err", getError)
		return false
	}
	if removeError := sharing.shareBucket.remove(callContext, "counts/"+token); !sharing.noteReach(removeError) {
		slog.Error("can't remove a share link's counts", "err", removeError)
		return false
	}
	sharing.updateLink(identity, token, func(link *shareLink) bool {
		if counts != nil {
			link.Counts = counts
		}
		link.Uncounted = false
		return true
	})
	return true
}

func (sharing *shares) readCounts(callContext context.Context, token string) (*viewerCounts, error) {
	stored, getError := sharing.shareBucket.get(callContext, "counts/"+token)
	switch {
	case errors.Is(getError, fs.ErrNotExist):
		return nil, nil
	case getError != nil:
		return nil, getError
	}
	counts := &viewerCounts{}
	if decodeError := json.Unmarshal(stored, counts); decodeError != nil {
		slog.Error("can't read a share link's counts", "err", decodeError)
		return nil, nil
	}
	return counts, nil
}

func (sharing *shares) fetchCounts(callContext context.Context, identity string) {
	type liveLink struct{ identity, token string }
	var live []liveLink
	now := time.Now()
	sharing.mutex.Lock()
	for sharedIdentity, shared := range sharing.moments {
		if identity != "" && sharedIdentity != identity {
			continue
		}
		for _, link := range shared.Links {
			if link.State == linkLive && !link.expired(now) {
				live = append(live, liveLink{sharedIdentity, link.Token})
			}
		}
	}
	sharing.mutex.Unlock()
	for _, link := range live {
		counts, getError := sharing.readCounts(callContext, link.token)
		if getError != nil {
			slog.Error("can't read a share link's counts", "err", getError)
			return
		}
		if counts == nil {
			continue
		}
		sharing.updateLink(link.identity, link.token, func(kept *shareLink) bool {
			if kept.State != linkLive {
				return false
			}
			kept.Counts = counts
			return true
		})
	}
}

// sharing.mutex is held while change runs, which reports whether it changed the link.
func (sharing *shares) updateLink(identity, token string, change func(link *shareLink) bool) {
	sharing.mutex.Lock()
	defer sharing.mutex.Unlock()
	links := sharing.moments[identity].Links
	if index := slices.IndexFunc(links, func(link shareLink) bool { return link.Token == token }); index >= 0 && change(&links[index]) {
		sharing.keepOrLog()
	}
}

// An unpointed Moment has a record not yet put, which may still name the copy it is removing.
func (sharing *shares) removeUnplayedCopies(callContext context.Context, unpointed map[string]bool) bool {
	type removal struct {
		kept *string
		name string
	}
	var removals []removal
	sharing.mutex.Lock()
	for identity, shared := range sharing.moments {
		playing := slices.ContainsFunc(shared.Links, shareLink.playing)
		if shared.Copy != "" && shared.Removing == "" && !playing {
			shared.Removing, shared.Copy, shared.MadeFrom, shared.Failure = shared.Copy, "", nil, ""
			sharing.keepOrLog()
		}
		if shared.Removing != "" && !unpointed[identity] {
			removals = append(removals, removal{&shared.Removing, shared.Removing})
		}
		if _, queued := sharing.making[identity]; shared.Sending != "" && !playing && !queued {
			removals = append(removals, removal{&shared.Sending, shared.Sending})
		}
	}
	sharing.mutex.Unlock()
	wentThrough := true
	for _, removal := range removals {
		if removeError := sharing.removeCopy(callContext, removal.name); !sharing.noteReach(removeError) {
			slog.Error("can't remove a share copy", "err", removeError)
			wentThrough = false
			continue
		}
		sharing.mutex.Lock()
		if *removal.kept == removal.name {
			*removal.kept = ""
			sharing.keepOrLog()
		}
		sharing.mutex.Unlock()
	}
	return wentThrough
}

func (sharing *shares) removeCopy(callContext context.Context, name string) error {
	for _, key := range []string{"copies/" + name + ".mp4", "copies/" + name + ".jpg"} {
		if removeError := sharing.shareBucket.remove(callContext, key); removeError != nil {
			return removeError
		}
	}
	return nil
}

func sharedFile(library []moment, identity string, inode uint64) (moment, bool) {
	index := slices.IndexFunc(library, func(listed moment) bool { return listed.Identity == identity && listed.inode == inode })
	if index < 0 {
		index = slices.IndexFunc(library, func(listed moment) bool { return listed.Identity == identity })
	}
	if index < 0 {
		return moment{}, false
	}
	return library[index], true
}

func (sharing *shares) makeCopy(identity string, inode uint64) {
	copyName, from, makeError := sharing.sendCopy(identity, inode)
	// Held so a pass can't remove the copy replaced while it still puts records naming it.
	sharing.passing.Lock()
	defer sharing.passing.Unlock()
	sharing.mutex.Lock()
	defer sharing.mutex.Unlock()
	delete(sharing.making, identity)
	shared := sharing.moments[identity]
	if !errors.Is(makeError, errNotSent) {
		delete(sharing.unsent, identity)
	}
	switch {
	case errors.Is(makeError, errNotSent):
		slog.Error("can't send a share copy", "err", makeError)
		delay := min(max(2*sharing.unsent[identity].delay, 30*time.Second), time.Hour)
		sharing.unsent[identity] = unsentCopy{delay, time.Now().Add(delay)}
		sharing.unreached = true
		sharing.poke()
		return
	case errors.Is(makeError, errDropped):
	case makeError != nil:
		slog.Error("can't make a share copy", "err", makeError)
		shown := lastLine(makeError)
		for index := range shared.Links {
			if shared.Links[index].State == linkPreparing {
				shared.Links[index].State, shared.Links[index].Error = linkFailed, shown
			}
		}
		if shared.Copy != "" {
			shared.Failure = shown
		}
	default:
		if shared.Copy != "" {
			// ponytail: a removal still pending for an earlier copy is dropped, leaving it in the bucket; keep a list if that ever matters.
			shared.Removing = shared.Copy
		}
		shared.Copy, shared.Sending, shared.MadeFrom, shared.Failure = copyName, "", &from, ""
	}
	sharing.keepOrLog()
	sharing.poke()
}

var (
	errNotSent = errors.New("the share copy couldn't be sent")
	errDropped = errors.New("the share copy is dropped for the re-trim behind it")
)

func (sharing *shares) sendCopy(identity string, inode uint64) (copyName string, from madeFrom, failure error) {
	if sharing.line.retrimming()[identity] {
		return "", madeFrom{}, errDropped
	}
	callContext := context.Background()
	library, listError := listLibrary(callContext, sharing.home, sharing.data)
	if listError != nil {
		return "", madeFrom{}, listError
	}
	listed, found := sharedFile(library, identity, inode)
	if !found {
		return "", madeFrom{}, errors.New("the Moment shared is gone")
	}
	opened, openError := sharing.home.Open(filepath.Join("Moments", listed.file))
	if openError != nil {
		return "", madeFrom{}, openError
	}
	defer opened.Close()
	momentInfo, statError := opened.Stat()
	if statError != nil {
		return "", madeFrom{}, statError
	}
	probed, readError := readSource(callContext, opened)
	if readError != nil {
		return "", madeFrom{}, readError
	}
	name := strings.ToLower(rand.Text())
	file := filepath.Join(sharing.data, ".sharing-"+name+".mp4")
	defer os.Remove(file)
	if copyError := copyToShare(callContext, opened, probed, file, sharing.reportProgress(identity, linkPreparing)); copyError != nil {
		return "", madeFrom{}, copyError
	}
	poster, grabError := grabFrame(callContext, opened, 0, 1200)
	if grabError != nil {
		return "", madeFrom{}, grabError
	}
	if sharing.line.retrimming()[identity] {
		return "", madeFrom{}, errDropped
	}
	copyFile, openError := os.Open(file)
	if openError != nil {
		return "", madeFrom{}, openError
	}
	defer copyFile.Close()
	copyInfo, statError := copyFile.Stat()
	if statError != nil {
		return "", madeFrom{}, statError
	}
	if sendingError := sharing.replaceSending(callContext, identity, name); sendingError != nil {
		return "", madeFrom{}, fmt.Errorf("%w: %w", errNotSent, sendingError)
	}
	reportUpload := sharing.reportProgress(identity, linkUploading)
	reportUpload(0)
	if putError := sharing.shareBucket.put(callContext, "copies/"+name+".mp4", copyFile, copyInfo.Size(), "video/mp4", func(sentBytes int64) {
		reportUpload(int(sentBytes * 100 / max(copyInfo.Size(), 1)))
	}); putError != nil {
		return "", madeFrom{}, fmt.Errorf("%w: %w", errNotSent, putError)
	}
	if putError := sharing.shareBucket.put(callContext, "copies/"+name+".jpg", bytes.NewReader(poster), int64(len(poster)), "image/jpeg", nil); putError != nil {
		return "", madeFrom{}, fmt.Errorf("%w: %w", errNotSent, putError)
	}
	return name, stampOf(momentInfo), nil
}

func (sharing *shares) reportProgress(identity string, state linkState) func(int) {
	return func(percent int) {
		sharing.mutex.Lock()
		defer sharing.mutex.Unlock()
		// A PUT's body can be read after the PUT returns, so a report may come once makeCopy is done.
		if _, queued := sharing.making[identity]; queued {
			sharing.making[identity] = copyProgress{state, percent}
		}
	}
}

// The name is kept before its first byte goes up, as the bucket is never listed.
func (sharing *shares) replaceSending(callContext context.Context, identity, name string) error {
	sharing.mutex.Lock()
	shared := sharing.moments[identity]
	leftover := shared.Sending
	sharing.mutex.Unlock()
	if leftover != "" {
		if removeError := sharing.removeCopy(callContext, leftover); removeError != nil {
			return removeError
		}
	}
	sharing.mutex.Lock()
	defer sharing.mutex.Unlock()
	shared.Sending = name
	return sharing.keep()
}

func videoFits(video probedStream) bool {
	return video.Codec == "h264" && avcProfiles[video.Profile] && video.PixelFormat == "yuv420p" && !hdrTransfers[video.Transfer] &&
		video.Width <= 1920 && video.Height <= 1080 && 1/video.frameLengthSeconds() <= 30.01 && video.BitRate <= 20_000_000
}

func audioFits(audio probedStream) bool {
	return audio.Codec == "aac" && audio.Profile == "LC" && audio.Channels == 2 && audio.SampleRate == 48000
}

func shareVideoFilters(video probedStream) string {
	scale := min(1, 1920/float64(video.Width), 1080/float64(video.Height))
	width, height := int(float64(video.Width)*scale)/2*2, int(float64(video.Height)*scale)/2*2
	var filters string
	if rate := 1 / video.frameLengthSeconds(); rate > 30.01 {
		for rate > 30.01 {
			rate /= 2
		}
		filters = "fps=" + strconv.FormatFloat(rate, 'f', -1, 64) + ","
	}
	if hdrTransfers[video.Transfer] {
		return filters + fmt.Sprintf("format=p010le|vaapi,hwupload,scale_vaapi=w=%d:h=%d:mode=default:format=p010,hwdownload,format=p010le,", width, height) +
			toneMap(video.Transfer) + ",format=nv12,hwupload"
	}
	return filters + fmt.Sprintf("format=nv12|vaapi,hwupload,scale_vaapi=w=%d:h=%d:mode=default:format=nv12", width, height)
}

func copyToShare(callContext context.Context, opened *os.File, probed source, file string, progress func(int)) error {
	if probed.video == nil {
		return errNoVideoStream
	}
	arguments := []string{"-nostdin", "-v", "error"}
	videoOptions := []string{"-c:v", "copy"}
	converting := !videoFits(*probed.video)
	encodedFile := file
	if converting {
		encodedFile = file + ".encoded"
		arguments = append(arguments, "-init_hw_device", "vaapi=va:/dev/dri/renderD128", "-filter_hw_device", "va",
			"-hwaccel", "vaapi", "-hwaccel_device", "va", "-hwaccel_output_format", "vaapi")
		videoOptions = []string{"-vf", shareVideoFilters(*probed.video), "-fps_mode", "passthrough", "-c:v", "h264_vaapi", "-profile:v", "high",
			"-rc_mode", "QVBR", "-global_quality", "20", "-b:v", "8M", "-maxrate", "8M", "-bufsize", "16M"}
	}
	arguments = append(arguments, "-i", input)
	audioMap, audioOptions := "1:a:0", []string{"-c:a", "aac", "-ac", "2", "-ar", "48000", "-b:a", "256k"}
	switch {
	case probed.audio == nil:
		arguments = append(arguments, "-f", "lavfi", "-t", strconv.FormatFloat(probed.durationSeconds, 'f', -1, 64), "-i", "anullsrc=r=48000:cl=stereo")
	case audioFits(*probed.audio):
		audioMap, audioOptions = fmt.Sprint("0:", probed.audio.Index), []string{"-c:a", "copy"}
	default:
		audioMap = fmt.Sprint("0:", probed.audio.Index)
	}
	muxingOptions := []string{"-map_metadata", "-1", "-map_chapters", "-1", "-fflags", "+bitexact", "-write_tmcd", "0", "-movflags", "+faststart", "-f", "mp4", "-y"}
	command := exec.CommandContext(callContext, "ffmpeg", slices.Concat(arguments,
		[]string{"-map", fmt.Sprint("0:", probed.video.Index)}, videoOptions, []string{"-map", audioMap}, audioOptions,
		[]string{"-progress", "pipe:1", "-stats_period", "0.1"}, muxingOptions, []string{"file:" + encodedFile})...)
	command.ExtraFiles, command.Stdout = []*os.File{opened}, &progressLines{lengthSeconds: probed.durationSeconds, report: progress}
	if converting {
		defer os.Remove(encodedFile)
	}
	if encodeError := runFFmpeg(command); encodeError != nil || !converting {
		return encodeError
	}
	// An encoder names itself in the MP4's sample entry, which only a stream copy leaves blank.
	return runFFmpeg(exec.CommandContext(callContext, "ffmpeg", slices.Concat([]string{"-nostdin", "-v", "error", "-i", "file:" + encodedFile, "-map", "0", "-c", "copy"},
		muxingOptions, []string{"file:" + file})...))
}
