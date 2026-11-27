package main

import (
	"bytes"
	"cmp"
	"errors"
	"io/fs"
	"maps"
	"os"
	"slices"
	"time"
)

type stats struct {
	Years          []int          `json:"years"`
	WatchedSeconds float64        `json:"watchedSeconds"`
	Moments        int            `json:"moments"`
	Plays          int            `json:"plays"`
	SecondsPerPlay float64        `json:"secondsPerPlay"`
	Loops          int            `json:"loops"`
	LoopsPerPlay   float64        `json:"loopsPerPlay"`
	DaysWatched    int            `json:"daysWatched"`
	Days           int            `json:"days"`
	Wall           []wallMoment   `json:"wall"`
	Source         *sourceChapter `json:"source"`
	LongestStay    *longestStay   `json:"longestStay"`
	When           *busiestTime   `json:"when"`
	Streak         *streak        `json:"streak"`
}

type streak struct {
	Days   int      `json:"days"`
	From   string   `json:"from"`
	To     string   `json:"to"`
	Played []string `json:"played"`
}

type busiestTime struct {
	Hour    int    `json:"hour"`
	Weekday string `json:"weekday"`
}

type longestStay struct {
	Title          string  `json:"title"`
	Started        string  `json:"started"`
	WatchedSeconds float64 `json:"watchedSeconds"`
	Loops          int     `json:"loops"`
	started        time.Time
}

type tally struct {
	Plays          int     `json:"plays"`
	WatchedSeconds float64 `json:"watchedSeconds"`
	latest         time.Time
}

type wallMoment struct {
	Title string `json:"title"`
	tally
	source string
}

type sourceTally struct {
	Name string `json:"name"`
	tally
}

type sourceChapter struct {
	sourceTally
	Moments []string      `json:"moments"`
	Next    []sourceTally `json:"next"`
}

func (counted *tally) add(play countedPlay) {
	counted.Plays++
	counted.WatchedSeconds += play.WatchedSeconds
	if play.started.After(counted.latest) {
		counted.latest = play.started
	}
}

func mostPlayedFirst(first, second tally) int {
	return cmp.Or(cmp.Compare(second.Plays, first.Plays), cmp.Compare(second.WatchedSeconds, first.WatchedSeconds), second.latest.Compare(first.latest))
}

type countedPlay struct {
	playReport
	started time.Time
}

const (
	wallSize           = 11
	nextSourcesShown   = 5
	countedFromSeconds = 5
	sourcesFrom        = 2
	stayFromLoops      = 2
	streakFromDays     = 3
	wallClockLayout    = "2006-01-02T15:04:05"
)

func countedPlays(home *os.Root) ([]countedPlay, error) {
	whole, readError := fs.ReadFile(home.FS(), playsLog)
	if errors.Is(readError, fs.ErrNotExist) {
		return nil, nil
	}
	if readError != nil {
		return nil, readError
	}
	type playKey struct{ moment, started string }
	last := map[playKey]playReport{}
	for line := range bytes.Lines(whole) {
		report, damaged := readReport(bytes.NewReader(line))
		if damaged == nil {
			last[playKey{report.Moment, report.Started}] = report
		}
	}
	plays := []countedPlay{}
	for _, report := range last {
		if report.WatchedSeconds+report.ListenedSeconds < countedFromSeconds && report.Loops < 1 {
			continue
		}
		started, _ := time.Parse(time.RFC3339Nano, report.Started) // checked by readReport
		plays = append(plays, countedPlay{report, started})
	}
	return plays, nil
}

func statsFor(plays []countedPlay, library []moment, year int, now time.Time) stats {
	answer := stats{Years: []int{}, Wall: []wallMoment{}}
	listed := map[string]moment{}
	for _, entry := range library {
		if _, seen := listed[entry.Identity]; entry.Identity != "" && !seen {
			listed[entry.Identity] = entry
		}
	}
	days := map[int]bool{}
	played := map[string]bool{}
	byMoment := map[string]*wallMoment{}
	bySource := map[string]*sourceTally{}
	var hours [24]int
	var weekdays [7]int
	for _, play := range plays {
		if !slices.Contains(answer.Years, play.started.Year()) {
			answer.Years = append(answer.Years, play.started.Year())
		}
		if play.started.Year() != year {
			continue
		}
		answer.Plays++
		answer.WatchedSeconds += play.WatchedSeconds
		answer.Loops += play.Loops
		days[play.started.YearDay()] = true
		played[play.Moment] = true
		hours[play.started.Hour()]++
		weekdays[play.started.Weekday()]++
		entry, kept := listed[play.Moment]
		if !kept {
			continue
		}
		if byMoment[play.Moment] == nil {
			byMoment[play.Moment] = &wallMoment{Title: entry.Title, source: entry.SourceName}
		}
		byMoment[play.Moment].add(play)
		if source := entry.SourceName; source != "" {
			if bySource[source] == nil {
				bySource[source] = &sourceTally{Name: source}
			}
			bySource[source].add(play)
		}
		stay := answer.LongestStay
		if play.Loops >= stayFromLoops && (stay == nil || cmp.Or(cmp.Compare(play.Loops, stay.Loops), cmp.Compare(play.WatchedSeconds, stay.WatchedSeconds), play.started.Compare(stay.started)) > 0) {
			answer.LongestStay = &longestStay{Title: entry.Title, Started: play.started.Format(wallClockLayout), WatchedSeconds: play.WatchedSeconds, Loops: play.Loops, started: play.started}
		}
	}
	slices.Sort(answer.Years)
	answer.Moments = len(played)
	answer.DaysWatched = len(days)
	if answer.Plays > 0 {
		answer.When = &busiestTime{
			Hour:    slices.Index(hours[:], slices.Max(hours[:])),
			Weekday: time.Weekday(slices.Index(weekdays[:], slices.Max(weekdays[:]))).String(),
		}
		answer.SecondsPerPlay = answer.WatchedSeconds / float64(answer.Plays)
		answer.LoopsPerPlay = float64(answer.Loops) / float64(answer.Plays)
	}
	switch {
	case year < now.Year():
		answer.Days = time.Date(year, time.December, 31, 0, 0, 0, 0, time.UTC).YearDay()
	case year == now.Year():
		answer.Days = now.YearDay()
	}
	dayOf := func(yearDay int) string {
		return time.Date(year, time.January, yearDay, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
	}
	longest := streak{Played: []string{}}
	runDays := 0
	for yearDay := 1; yearDay <= 366; yearDay++ {
		if !days[yearDay] {
			runDays = 0
			continue
		}
		runDays++
		longest.Played = append(longest.Played, dayOf(yearDay))
		if runDays >= longest.Days {
			longest.Days, longest.From, longest.To = runDays, dayOf(yearDay-runDays+1), dayOf(yearDay)
		}
	}
	if longest.Days >= streakFromDays {
		answer.Streak = &longest
	}
	moments := slices.SortedFunc(maps.Values(byMoment), func(first, second *wallMoment) int {
		return mostPlayedFirst(first.tally, second.tally)
	})
	for _, ranked := range moments[:min(len(moments), wallSize)] {
		answer.Wall = append(answer.Wall, *ranked)
	}
	sources := slices.SortedFunc(maps.Values(bySource), func(first, second *sourceTally) int {
		return mostPlayedFirst(first.tally, second.tally)
	})
	if len(sources) >= sourcesFrom {
		answer.Source = &sourceChapter{sourceTally: *sources[0], Moments: []string{}, Next: []sourceTally{}}
		for _, ranked := range moments {
			if ranked.source == answer.Source.Name {
				answer.Source.Moments = append(answer.Source.Moments, ranked.Title)
			}
		}
		for _, next := range sources[1:min(len(sources), 1+nextSourcesShown)] {
			answer.Source.Next = append(answer.Source.Next, *next)
		}
	}
	return answer
}
