package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

type yearStats struct {
	Years          []int             `json:"years"`
	WatchedSeconds float64           `json:"watchedSeconds"`
	Moments        int               `json:"moments"`
	Plays          int               `json:"plays"`
	SecondsPerPlay float64           `json:"secondsPerPlay"`
	Loops          int               `json:"loops"`
	LoopsPerPlay   float64           `json:"loopsPerPlay"`
	DaysWatched    int               `json:"daysWatched"`
	Days           int               `json:"days"`
	Wall           []wallRow         `json:"wall"`
	Source         *sourceChapterRow `json:"source"`
	LongestStay    *longestStayRow   `json:"longestStay"`
	When           *whenRow          `json:"when"`
	Streak         *streakRow        `json:"streak"`
}

type streakRow struct {
	Days   int      `json:"days"`
	From   string   `json:"from"`
	To     string   `json:"to"`
	Played []string `json:"played"`
}

type whenRow struct {
	Hour    int    `json:"hour"`
	Weekday string `json:"weekday"`
}

type longestStayRow struct {
	Title          string  `json:"title"`
	Started        string  `json:"started"`
	WatchedSeconds float64 `json:"watchedSeconds"`
	Loops          int     `json:"loops"`
}

type sourceRow struct {
	Name           string  `json:"name"`
	Plays          int     `json:"plays"`
	WatchedSeconds float64 `json:"watchedSeconds"`
}

type sourceChapterRow struct {
	sourceRow
	Moments []string    `json:"moments"`
	Next    []sourceRow `json:"next"`
}

type wallRow struct {
	Title          string  `json:"title"`
	Plays          int     `json:"plays"`
	WatchedSeconds float64 `json:"watchedSeconds"`
}

func TestStatsCountPlaysOfFiveSecondsOrALoop(t *testing.T) {
	home := emptyLibrary(t)
	writeLog(t, home,
		played("2025-03-01T10:00:00.000000Z", "2025-06-01T20:00:00.000+02:00", 3, 2, 0),
		played("2025-03-01T10:00:00.000000Z", "2025-06-02T20:00:00.000+02:00", 4.9, 0, 0),
		played("2025-03-02T10:00:00.000000Z", "2025-06-02T21:00:00.000+02:00", 1, 0, 1),
		played("2025-03-02T10:00:00.000000Z", "2025-06-03T21:00:00.000+02:00", 0, 4, 0),
		played("2025-03-03T10:00:00.000000Z", "2025-06-04T21:00:00.000+02:00", 2, 0, 0),
		`{"moment":"2025-03-03T10:00:00.000000Z","started":"2025-06-04T21:00:`,
		played("2025-03-03T10:00:00.000000Z", "2025-06-04T21:00:00.000+02:00", 20, 0, 3),
		played("2025-03-01T10:00:00.000000Z", "2025-06-05T21:00:00.000+02:00", 60, 0, 2),
		played("2025-03-01T10:00:00.000000Z", "2025-06-05T21:00:00.000+02:00", 6, 0, 0),
	)
	server := serve(t, home)

	got := statsOf(t, server, 2025)
	want := yearStats{
		Years:          []int{2025},
		WatchedSeconds: 30,
		Moments:        3,
		Plays:          4,
		SecondsPerPlay: 7.5,
		Loops:          4,
		LoopsPerPlay:   1,
		DaysWatched:    4,
		Days:           365,
		Wall:           []wallRow{},
		When:           &whenRow{Hour: 21, Weekday: "Sunday"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("2025's Stats:\n got %+v\nwant %+v", got, want)
	}
}

func TestAPlayBelongsToTheDayAndYearOfItsOwnStart(t *testing.T) {
	home := emptyLibrary(t)
	writeLog(t, home,
		played("2025-03-01T10:00:00.000000Z", "2023-06-01T20:00:00.000+02:00", 4, 0, 0),
		played("2025-03-01T10:00:00.000000Z", "2024-12-31T23:59:50.000-05:00", 10, 0, 0),
		played("2025-03-01T10:00:00.000000Z", "2025-01-01T00:30:00.000+01:00", 10, 0, 0),
		played("2025-03-01T10:00:00.000000Z", "2025-03-10T23:59:00.000+01:00", 10, 0, 0),
		played("2025-03-01T10:00:00.000000Z", "2025-03-11T00:01:00.000+01:00", 10, 0, 0),
		played("2025-03-01T10:00:00.000000Z", "2025-03-10T23:30:00.000-08:00", 10, 0, 0),
	)
	server := serve(t, home)

	for year, want := range map[int]struct{ plays, daysWatched, days int }{2024: {1, 1, 366}, 2025: {4, 3, 365}} {
		got := statsOf(t, server, year)
		if got.Plays != want.plays || got.DaysWatched != want.daysWatched || got.Days != want.days {
			t.Errorf("%d holds %d Plays on %d of %d days, want %d on %d of %d", year, got.Plays, got.DaysWatched, got.Days, want.plays, want.daysWatched, want.days)
		}
		if !slices.Equal(got.Years, []int{2024, 2025}) {
			t.Errorf("Stats list the years %v, want 2024 and 2025", got.Years)
		}
	}
	now := time.Now()
	if got := statsOf(t, server, now.Year()); got.Plays != 0 || got.Days != now.YearDay() {
		t.Errorf("the running year holds %d Plays of %d days, want none of the %d so far", got.Plays, got.Days, now.YearDay())
	}
}

func TestTheWallIsTheElevenMomentsInTheLibraryPlayedMost(t *testing.T) {
	home := emptyLibrary(t)
	identity := func(number int) string { return fmt.Sprintf("2025-02-%02dT10:00:00.000000Z", number) }
	titles := []string{"First", "Renamed", "Tie, more time", "Tie, less time", "Tie, later", "Tie, earlier",
		"Seventh", "Eighth", "Ninth", "Tenth", "Eleventh", "Twelfth", "Played in 2024"}
	for index, title := range titles {
		clip(t, filepath.Join(home, "Moments", title+".mp4"), "-t", "1", "-c:v", "libx264", "-c:a", "aac", "-movflags", "+use_metadata_tags",
			"-metadata", "creation_time="+identity(index+1), "-metadata", "moments.source_name=Clip")
	}
	var lines []string
	plays := func(number, count int, watchedSeconds float64, lastDay int) {
		for day := lastDay - count + 1; day <= lastDay; day++ {
			lines = append(lines, played(identity(number), fmt.Sprintf("2025-05-%02dT20:00:00.000+02:00", day), watchedSeconds, 0, 0))
		}
	}
	plays(20, 10, 10, 10)
	plays(1, 5, 10, 10)
	plays(2, 4, 10, 10)
	plays(3, 3, 10, 10)
	plays(4, 3, 6, 10)
	plays(5, 2, 10, 3)
	plays(6, 2, 10, 2)
	for number := 7; number <= 12; number++ {
		plays(number, 1, float64(19-number), 10)
	}
	lines = append(lines, played(identity(13), "2024-05-01T20:00:00.000+02:00", 600, 0, 9))
	writeLog(t, home, lines...)
	server := serve(t, home)

	want := []wallRow{{"First", 5, 50}, {"Renamed", 4, 40}, {"Tie, more time", 3, 30}, {"Tie, less time", 3, 18},
		{"Tie, later", 2, 20}, {"Tie, earlier", 2, 20}, {"Seventh", 1, 12}, {"Eighth", 1, 11}, {"Ninth", 1, 10},
		{"Tenth", 1, 9}, {"Eleventh", 1, 8}}
	got := statsOf(t, server, 2025)
	if !reflect.DeepEqual(got.Wall, want) {
		t.Errorf("the wall:\n got %v\nwant %v", got.Wall, want)
	}
	if got.Plays != 35 || got.Moments != 13 {
		t.Errorf("2025 holds %d Plays of %d Moments, want 35 of 13, the deleted Moment's among them", got.Plays, got.Moments)
	}

	if failure := os.Rename(filepath.Join(home, "Moments/Renamed.mp4"), filepath.Join(home, "Moments/Given a name.mp4")); failure != nil {
		t.Fatal(failure)
	}
	want[1].Title = "Given a name"
	if got := statsOf(t, server, 2025).Wall; !reflect.DeepEqual(got, want) {
		t.Errorf("the wall after a rename in Files:\n got %v\nwant %v", got, want)
	}
}

func TestStatsReadTheLogAgainEachTimeAndAfterARestart(t *testing.T) {
	home := emptyLibrary(t)
	writeLog(t, home, played("2025-03-01T10:00:00.000000Z", "2025-06-01T20:00:00.000+02:00", 10, 0, 0))
	server := serve(t, home)
	statsOf(t, server, 2025)

	reportPlay(t, server, played("2025-03-01T10:00:00.000000Z", "2025-06-02T20:00:00.000+02:00", 10, 0, 0))
	if got := statsOf(t, server, 2025).Plays; got != 2 {
		t.Errorf("after a Play is reported, 2025 holds %d Plays, want 2", got)
	}
	if got := statsOf(t, serve(t, home), 2025).Plays; got != 2 {
		t.Errorf("after a restart, 2025 holds %d Plays, want 2", got)
	}
}

func TestStatsRefuseAYearThatIsntANumber(t *testing.T) {
	server := serve(t, emptyLibrary(t))

	for _, query := range []string{"", "?year=", "?year=last"} {
		if got, _ := ask(t, server, http.MethodGet, "/api/stats"+query, ""); got != http.StatusBadRequest {
			t.Errorf("GET /api/stats%s: %d, want %d", query, got, http.StatusBadRequest)
		}
	}
}

func TestTheSourceReturnedToHasTheMostPlaysOfMomentsInTheLibrary(t *testing.T) {
	home := emptyLibrary(t)
	identity := func(number int) string { return fmt.Sprintf("2025-02-%02dT10:00:00.000000Z", number) }
	library := []struct{ title, source string }{{"The hall", "Arrival"}, {"The end", "Arrival"}, {"Never played", "Arrival"},
		{"Desert", "Baraka"}, {"Song", "Coco"}, {"Sand", "Dune"}, {"Garden", "Eden"}, {"Snow", "Fargo"}, {"Orbit", "Gravity"}}
	for index, saved := range library {
		inLibrary(t, home, saved.title, identity(index+1), saved.source)
	}
	clip(t, filepath.Join(home, "Moments", "No Source name.mp4"), "-t", "1", "-c:v", "libx264", "-c:a", "aac", "-movflags", "+use_metadata_tags",
		"-metadata", "creation_time="+identity(10), "-metadata", "moments.source_path=Films/Unnamed.mkv")
	var lines []string
	started := time.Date(2025, time.January, 1, 20, 0, 0, 0, time.FixedZone("", 2*60*60))
	plays := func(number, count int, watchedSeconds float64) {
		for range count {
			started = started.AddDate(0, 0, 1)
			lines = append(lines, played(identity(number), started.Format(time.RFC3339Nano), watchedSeconds, 0, 0))
		}
	}
	plays(20, 9, 10)
	plays(10, 8, 10)
	plays(1, 2, 10)
	plays(2, 3, 10)
	plays(4, 4, 600)
	for number := 5; number <= 9; number++ {
		plays(number, 1, float64(20-number))
	}
	lines = append(lines,
		played(identity(1), "2024-05-01T20:00:00.000+02:00", 10, 0, 0),
		played(identity(2), "2024-05-02T20:00:00.000+02:00", 10, 0, 0),
		played(identity(20), "2024-05-03T20:00:00.000+02:00", 10, 0, 0),
		played(identity(10), "2024-05-04T20:00:00.000+02:00", 10, 0, 0))
	writeLog(t, home, lines...)
	server := serve(t, home)

	want := &sourceChapterRow{
		sourceRow: sourceRow{"Arrival", 5, 50},
		Moments:   []string{"The end", "The hall"},
		Next:      []sourceRow{{"Baraka", 4, 2400}, {"Coco", 1, 15}, {"Dune", 1, 14}, {"Eden", 1, 13}, {"Fargo", 1, 12}},
	}
	if got := statsOf(t, server, 2025).Source; !reflect.DeepEqual(got, want) {
		t.Errorf("2025's Source returned to:\n got %+v\nwant %+v", got, want)
	}
	if got := statsOf(t, server, 2024).Source; got != nil {
		t.Errorf("2024 played one Source still in the Library, yet names %+v as the one returned to", got)
	}
}

func TestTheLongestStayIsThePlayWithTheMostLoopsOfAMomentInTheLibrary(t *testing.T) {
	home := emptyLibrary(t)
	inLibrary(t, home, "Shorter", "2025-02-01T10:00:00.000000Z", "Arrival")
	inLibrary(t, home, "Longer", "2025-02-02T10:00:00.000000Z", "Baraka")
	writeLog(t, home,
		played("2025-02-01T10:00:00.000000Z", "2025-03-01T20:00:00.000+01:00", 40, 0, 4),
		played("2025-02-02T10:00:00.000000Z", "2025-12-31T23:30:00.000-08:00", 50, 0, 4),
		played("2025-02-02T10:00:00.000000Z", "2025-04-01T20:00:00.000+02:00", 90, 0, 3),
		played("2025-02-09T10:00:00.000000Z", "2025-05-01T20:00:00.000+02:00", 900, 0, 30),
		played("2025-02-01T10:00:00.000000Z", "2024-03-01T20:00:00.000+01:00", 40, 0, 1),
		played("2025-02-09T10:00:00.000000Z", "2024-05-01T20:00:00.000+02:00", 900, 0, 30),
	)
	server := serve(t, home)

	want := &longestStayRow{Title: "Longer", Started: "2025-12-31T23:30:00", WatchedSeconds: 50, Loops: 4}
	if got := statsOf(t, server, 2025).LongestStay; !reflect.DeepEqual(got, want) {
		t.Errorf("2025's longest stay:\n got %+v\nwant %+v", got, want)
	}
	if got := statsOf(t, server, 2024).LongestStay; got != nil {
		t.Errorf("2024's Plays of Moments in the Library loop once at most, yet its longest stay is %+v", got)
	}
}

func TestWhenNamesTheHourAndWeekdayMostPlaysBeganOnTheirOwnClock(t *testing.T) {
	home := emptyLibrary(t)
	var lines []string
	for _, started := range []string{"2025-06-02T21:10:00.000+02:00", "2025-06-03T21:50:00.000-05:00", "2025-06-08T21:00:00.000Z",
		"2025-06-08T09:00:00.000Z", "2025-06-15T09:00:00.000+09:00", "2025-06-22T23:59:00.000-08:00", "2025-06-01T23:30:00.000-03:00"} {
		lines = append(lines, played("2025-02-01T10:00:00.000000Z", started, 10, 0, 0))
	}
	writeLog(t, home, lines...)
	server := serve(t, home)

	want := &whenRow{Hour: 21, Weekday: "Sunday"}
	if got := statsOf(t, server, 2025).When; !reflect.DeepEqual(got, want) {
		t.Errorf("2025's Plays of a deleted Moment began most:\n got %+v\nwant %+v", got, want)
	}
	if got := statsOf(t, server, 2024).When; got != nil {
		t.Errorf("2024 has no Play, yet says when they began: %+v", got)
	}
}

func TestTheLongestStreakIsTheLatestLongestRunOfDaysInTheYear(t *testing.T) {
	home := emptyLibrary(t)
	var lines []string
	for _, started := range []string{"2024-12-30T20:00:00.000+01:00", "2024-12-31T20:00:00.000+01:00", "2025-01-01T20:00:00.000+01:00",
		"2025-03-01T20:00:00.000+01:00", "2025-03-02T20:00:00.000+01:00", "2025-03-03T20:00:00.000+01:00",
		"2025-06-09T20:00:00.000+02:00", "2025-06-10T08:00:00.000+02:00", "2025-06-10T20:00:00.000+02:00", "2025-06-11T23:30:00.000-08:00",
		"2025-12-31T20:00:00.000+01:00"} {
		lines = append(lines, played("2025-02-01T10:00:00.000000Z", started, 10, 0, 0))
	}
	writeLog(t, home, lines...)
	server := serve(t, home)

	want := &streakRow{Days: 3, From: "2025-06-09", To: "2025-06-11",
		Played: []string{"2025-01-01", "2025-03-01", "2025-03-02", "2025-03-03", "2025-06-09", "2025-06-10", "2025-06-11", "2025-12-31"}}
	if got := statsOf(t, server, 2025).Streak; !reflect.DeepEqual(got, want) {
		t.Errorf("2025's longest streak of a deleted Moment's Plays:\n got %+v\nwant %+v", got, want)
	}
	if got := statsOf(t, server, 2024).Streak; got != nil {
		t.Errorf("2024 holds 2 days in a row, yet its longest streak is %+v", got)
	}
}

func inLibrary(t *testing.T, home, title, identity, source string) {
	t.Helper()
	clip(t, filepath.Join(home, "Moments", title+".mp4"), "-t", "1", "-c:v", "libx264", "-c:a", "aac", "-movflags", "+use_metadata_tags",
		"-metadata", "creation_time="+identity, "-metadata", "moments.source_name="+source)
}

func played(moment, started string, watchedSeconds, listenedSeconds float64, loops int) string {
	return fmt.Sprintf(`{"moment":%q,"started":%q,"watched_s":%g,"listened_s":%g,"loops":%d,"queue":false,"title":"Logged","source":"Clip","device":"Mac"}`,
		moment, started, watchedSeconds, listenedSeconds, loops)
}

func writeLog(t *testing.T, home string, lines ...string) {
	t.Helper()
	folder := filepath.Join(home, "Moments/.moments")
	if failure := os.MkdirAll(folder, 0o755); failure != nil {
		t.Fatal(failure)
	}
	if failure := os.WriteFile(filepath.Join(folder, "plays.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); failure != nil {
		t.Fatal(failure)
	}
}

func statsOf(t *testing.T, server *httptest.Server, year int) (stats yearStats) {
	t.Helper()
	response, failure := http.Get(fmt.Sprintf("%s/api/stats?year=%d", server.URL, year))
	if failure != nil {
		t.Fatal(failure)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("Stats for %d answer %s", year, response.Status)
	}
	if failure := json.NewDecoder(response.Body).Decode(&stats); failure != nil {
		t.Fatal(failure)
	}
	return stats
}
