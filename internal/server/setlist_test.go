// Copyright 2026 defsub
//
// This file is part of TakeoutFM.
//
// TakeoutFM is free software: you can redistribute it and/or modify it under the
// terms of the GNU Affero General Public License as published by the Free
// Software Foundation, either version 3 of the License, or (at your option)
// any later version.
//
// TakeoutFM is distributed in the hope that it will be useful, but WITHOUT ANY
// WARRANTY; without even the implied warranty of MERCHANTABILITY or FITNESS
// FOR A PARTICULAR PURPOSE.  See the GNU Affero General Public License for
// more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with TakeoutFM.  If not, see <https://www.gnu.org/licenses/>.

package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"takeoutfm.dev/takeout/internal/music"
	"takeoutfm.dev/takeout/lib/client"
	"takeoutfm.dev/takeout/lib/gorm"
	"takeoutfm.dev/takeout/lib/setlist"
	"takeoutfm.dev/takeout/model"
	"takeoutfm.dev/takeout/spiff"

	. "takeoutfm.dev/takeout/view"
)

func TestSetlistQuery(t *testing.T) {
	r := httptest.NewRequest("GET", "/api/artists/1/setlists", nil)
	q, page, search, err := setlistQuery(r)
	if err != nil || page != 1 || search || q != (setlist.Query{}) {
		t.Errorf("expected newest shows, got %+v %d %v %v", q, page, search, err)
	}

	r = httptest.NewRequest("GET",
		"/api/artists/1/setlists?p=2&date=2022-10-27&year=2022&city=Tampa&state=FL&country=US&venue=Amalie+Arena&tour=Legacy", nil)
	q, page, search, err = setlistQuery(r)
	if err != nil {
		t.Fatal(err)
	}
	want := setlist.Query{
		Date:        time.Date(2022, 10, 27, 0, 0, 0, 0, time.UTC),
		Year:        2022,
		CityName:    "Tampa",
		StateCode:   "FL",
		CountryCode: "US",
		VenueName:   "Amalie Arena",
		TourName:    "Legacy",
	}
	if page != 2 || !search || q != want {
		t.Errorf("got %+v page %d search %v", q, page, search)
	}

	r = httptest.NewRequest("GET", "/api/artists/1/setlists?country=gb&city=+London+", nil)
	q, _, _, err = setlistQuery(r)
	if err != nil || q.CountryCode != "GB" || q.CityName != "London" {
		t.Errorf("expected GB and London, got %+v %v", q, err)
	}

	long := strings.Repeat("x", setlistMaxTextLen+1)
	for _, bad := range []string{"p=0", "p=x", "p=501", "date=10-27-2022",
		"date=1850-01-01", "date=3000-01-01", "year=x", "year=0", "year=1899",
		"year=99999", "city=" + long, "venue=" + long, "tour=" + long,
		"city=a%0d%0ab", "venue=a%00b", "country=USA", "country=U", "country=U%26",
		"state=F+L", "state=FL%3Fx", "state=ABCDEFGHI"} {
		r = httptest.NewRequest("GET", "/api/artists/1/setlists?"+bad, nil)
		if _, _, _, err := setlistQuery(r); err == nil {
			t.Errorf("expected error for %s", bad)
		}
	}
}

func TestSetlistErr(t *testing.T) {
	tests := []struct {
		err  error
		code int
	}{
		{setlist.ErrNoApiKey, http.StatusNotFound},
		{music.ErrArtistNoMBID, http.StatusNotFound},
		{music.ErrNoSetlists, http.StatusNotFound},
		{&client.StatusError{Code: 404}, http.StatusNotFound},
		{fmt.Errorf("wrapped: %w", &client.StatusError{Code: 404}), http.StatusNotFound},
		{&client.StatusError{Code: 429}, http.StatusBadGateway},
		{fmt.Errorf("%w: 1000 requests to api.setlist.fm", client.ErrDailyLimit), http.StatusBadGateway},
		{errors.New("timeout"), http.StatusBadGateway},
	}
	for _, tc := range tests {
		w := httptest.NewRecorder()
		setlistErr(w, tc.err)
		if w.Code != tc.code {
			t.Errorf("%v: got %d, want %d", tc.err, w.Code, tc.code)
		}
	}
}

func artistResource(t *testing.T, res string, handler http.HandlerFunc) int {
	r := httptest.NewRequest("GET", "/api/artists/"+TestArtistID+"/"+res, nil)
	r.SetPathValue(ParamID, TestArtistID)
	r.SetPathValue(ParamRes, res)
	r = withContext(r, NewTestContext(t))
	w := httptest.NewRecorder()
	handler(w, r)
	return w.Code
}

func TestApiArtistSetlistsNotFound(t *testing.T) {
	// the test artist has no MusicBrainz ID and there's no api key
	for _, res := range []string{ResSetlists, ResTour} {
		if code := artistResource(t, res, apiArtistGetResource); code != http.StatusNotFound {
			t.Errorf("%s: expected 404, got %d", res, code)
		}
	}
	if code := artistResource(t, ResTour, apiArtistGetPlaylist); code != http.StatusNotFound {
		t.Errorf("tour playlist: expected 404, got %d", code)
	}
}

func TestSetlistURL(t *testing.T) {
	for link, want := range map[string]string{
		"https://www.setlist.fm/setlist/x-23be88f3.html": "https://www.setlist.fm/setlist/x-23be88f3.html",
		"http://www.setlist.fm/setlist/x.html":           "",
		"https://setlist.fm.evil.example/x":              "",
		"https://evil.example/www.setlist.fm/":           "",
		"https://user@www.setlist.fm/x":                  "",
		"javascript:alert(1)":                            "",
		"":                                               "",
	} {
		if got := setlistURL(link); got != want {
			t.Errorf("%q: got %q, want %q", link, got, want)
		}
	}
}

// setlistFMContext is a test context whose music talks to a fake setlist.fm
// that serves one setlist by Iron Maiden, who isn't in the test library. It
// returns the setlist's id and the paths requested. The id isn't 23be88f3
// since the music database is shared by tests and setlists are kept in it.
func setlistFMContext(t *testing.T) (*TestContext, string, *[]string) {
	data, err := os.ReadFile("../../lib/setlist/test/artist_ca891d65-d9b0-4258-89f7-e6ba29d83767_2022_1.json")
	if err != nil {
		t.Fatal(err)
	}
	var page setlist.SetlistPage
	if err := json.Unmarshal(data, &page); err != nil {
		t.Fatal(err)
	}
	served := page.Setlist[1]
	show, _ := json.Marshal(served)
	var requests []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.URL.RawPath+r.URL.Path)
		if r.URL.Path == "/setlist/"+served.Id {
			w.Header().Set("Content-Type", "application/json")
			w.Write(show)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)

	ctx := NewTestContext(t)
	cfg := ctx.Config()
	cfg.Setlist.ApiKey = "test"
	cfg.Setlist.BaseURL = srv.URL
	cfg.Setlist.Client.CacheDir = t.TempDir()
	ctx.m = music.NewMusic(cfg)
	if err := ctx.m.Open(t.Context()); err != nil {
		t.Fatal(err)
	}
	return ctx, served.Id, &requests
}

func TestApiSetlistGetInvalidID(t *testing.T) {
	ctx, _, requests := setlistFMContext(t)
	for _, id := range []string{"", ".", "..", "../artist/x", "a/b", "a?p=1",
		"a#x", "a\r\nX: y", "23BE88F3", "doesnotexist"} {
		for _, handler := range []http.HandlerFunc{apiSetlistGet, apiSetlistGetPlaylist} {
			r := httptest.NewRequest("GET", "/api/setlists/x", nil)
			r.SetPathValue(ParamID, id)
			r = withContext(r, ctx)
			w := httptest.NewRecorder()
			handler(w, r)
			if w.Code != http.StatusNotFound {
				t.Errorf("%q: expected 404, got %d", id, w.Code)
			}
		}
		r := httptest.NewRequest("GET", "/setlists/x", nil)
		r.SetPathValue(ParamID, id)
		if _, _, err := setlistPageView(ctx, r); !errors.Is(err, ErrNotFound) {
			t.Errorf("%q: expected page not found, got %v", id, err)
		}
	}
	if len(*requests) != 0 {
		t.Errorf("expected no setlist.fm requests, got %v", *requests)
	}
}

func TestApiSetlistGetNotInLibrary(t *testing.T) {
	ctx, id, requests := setlistFMContext(t)
	for _, handler := range []http.HandlerFunc{apiSetlistGet, apiSetlistGetPlaylist} {
		r := httptest.NewRequest("GET", "/api/setlists/"+id, nil)
		r.SetPathValue(ParamID, id)
		r = withContext(r, ctx)
		w := httptest.NewRecorder()
		handler(w, r)
		if w.Code != http.StatusNotFound {
			t.Errorf("expected 404 for an artist not in the library, got %d", w.Code)
		}
	}
	r := httptest.NewRequest("GET", "/setlists/"+id, nil)
	r.SetPathValue(ParamID, id)
	if _, _, err := setlistPageView(ctx, r); !errors.Is(err, ErrNotFound) {
		t.Errorf("expected page not found, got %v", err)
	}
	plist := spiff.NewPlaylist(spiff.TypeMusic)
	plist.Spiff.Entries = []spiff.Entry{{Ref: "/music/setlists/" + id}}
	if err := Resolve(ctx, plist); err == nil {
		t.Error("expected resolve error for an artist not in the library")
	}
	// fetched once, then from the setlists table
	if len(*requests) != 1 {
		t.Errorf("expected one setlist.fm request, got %v", *requests)
	}
}

func TestApiSetlistGetNoApiKey(t *testing.T) {
	for _, handler := range []http.HandlerFunc{apiSetlistGet, apiSetlistGetPlaylist} {
		r := httptest.NewRequest("GET", "/api/setlists/23be88f3", nil)
		r.SetPathValue(ParamID, "23be88f3")
		r = withContext(r, NewTestContext(t))
		w := httptest.NewRecorder()
		handler(w, r)
		if w.Code != http.StatusNotFound {
			t.Errorf("expected 404, got %d", w.Code)
		}
	}
}

func TestResolveSetlistRefNoApiKey(t *testing.T) {
	ctx := NewTestContext(t)
	plist := spiff.NewPlaylist(spiff.TypeMusic)
	plist.Spiff.Entries = []spiff.Entry{{Ref: "/music/setlists/23be88f3"}}
	err := Resolve(ctx, plist)
	if !errors.Is(err, setlist.ErrNoApiKey) {
		t.Errorf("expected ErrNoApiKey, got %v", err)
	}
	if setlistsRegexp.MatchString("/music/setlists/../x") {
		t.Error("expected invalid id not to match")
	}
}

func testSetlistTracks() music.SetlistTracks {
	track := model.Track{Artist: "test artist", Title: "test title", ReleaseTitle: "test release"}
	return music.SetlistTracks{
		Setlist: setlist.Setlist{
			Id:        "23be88f3",
			EventDate: "27-10-2022",
			Artist:    setlist.Artist{Name: "Test Artist"},
			Venue: setlist.Venue{Name: "Amalie Arena",
				City: setlist.City{Name: "Tampa", StateCode: "FL",
					Country: setlist.Country{Code: "US"}}},
			Tour: setlist.Tour{Name: "Legacy of the Beast"},
			Url:  "https://www.setlist.fm/setlist/test-artist/2022/amalie-arena-tampa-fl-23be88f3.html",
		},
		Songs: []music.SetlistSong{
			{Name: "Intro", Tape: true, Tracks: []model.Track{track}},
			{Name: "test title", Tracks: []model.Track{track}},
			{Name: "missing"},
			{Name: "test title", Encore: 1, Tracks: []model.Track{track}},
		},
	}
}

func TestSetlistView(t *testing.T) {
	ctx := NewTestContext(t)
	v := SetlistView(ctx, testSetlistTracks())
	s := v.Show
	if s.ID != "23be88f3" || s.Venue != "Amalie Arena" || s.City != "Tampa" ||
		s.State != "FL" || s.Country != "US" || s.Tour != "Legacy of the Beast" {
		t.Errorf("unexpected show %+v", s)
	}
	if !s.Date.Equal(time.Date(2022, 10, 27, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("unexpected date %s", s.Date)
	}
	if s.Songs != 3 || s.Matched != 2 {
		t.Errorf("expected 2 of 3 matched, got %d of %d", s.Matched, s.Songs)
	}
	if len(v.Songs) != 4 || v.Songs[2].Tracks == nil || len(v.Songs[2].Tracks) != 0 {
		t.Errorf("expected empty tracks for missing song, got %+v", v.Songs)
	}
	// tape isn't numbered, and numbers continue into the encore
	var nums []int
	for _, song := range v.Songs {
		nums = append(nums, song.Num)
	}
	if fmt.Sprint(nums) != "[0 1 2 3]" {
		t.Errorf("unexpected numbers %v", nums)
	}
}

func TestStateCode(t *testing.T) {
	for in, out := range map[string]string{"FL": "FL", "NSW": "NSW", "19": "", "E7": "", "": ""} {
		if got := stateCode(in); got != out {
			t.Errorf("stateCode(%q) = %q, want %q", in, got, out)
		}
	}
}

func TestSetlistPlaylist(t *testing.T) {
	ctx := NewTestContext(t)
	plist := SetlistPlaylist(ctx, testSetlistTracks(), "/api/setlists/23be88f3/playlist")
	if plist.Spiff.Title != "Amalie Arena, Tampa" {
		t.Errorf("unexpected title %q", plist.Spiff.Title)
	}
	if plist.Spiff.Creator != "Test Artist" {
		t.Errorf("unexpected creator %q", plist.Spiff.Creator)
	}
	// tape is left out
	if len(plist.Spiff.Entries) != 2 {
		t.Errorf("expected 2 entries, got %d", len(plist.Spiff.Entries))
	}

	s := setlist.Setlist{Artist: setlist.Artist{Name: "Just Artist"}}
	if title := setlistTitle(s); title != "Just Artist" {
		t.Errorf("unexpected title %q", title)
	}
}

func TestTourPlaylist(t *testing.T) {
	ctx := NewTestContext(t)
	artist := model.Artist{Name: "test artist"}
	tour := music.TourSetlist{SetlistTracks: testSetlistTracks(), Tour: "Legacy of the Beast", Shows: 20}
	plist := TourPlaylist(ctx, artist, tour, "/api/artists/1/tour/playlist")
	if plist.Spiff.Title != "test artist – Legacy of the Beast" {
		t.Errorf("unexpected title %q", plist.Spiff.Title)
	}
	if len(plist.Spiff.Entries) != 2 {
		t.Errorf("expected 2 entries, got %d", len(plist.Spiff.Entries))
	}
	tour.Tour = ""
	if title := tourTitle(artist, tour); title != "test artist – Tour Setlist" {
		t.Errorf("unexpected title %q", title)
	}

	v := TourSetlistView(ctx, artist, tour)
	if v.Shows != 20 || v.Total != 3 || v.Matched != 2 {
		t.Errorf("unexpected tour view %+v", v)
	}
}

func renderPage(t *testing.T, name string, v any) string {
	var b strings.Builder
	if err := NewTestContext(t).Template().ExecuteTemplate(&b, name, v); err != nil {
		t.Fatalf("%s: %s", name, err)
	}
	return b.String()
}

func expectContains(t *testing.T, name, body string, want ...string) {
	for _, w := range want {
		if !strings.Contains(body, w) {
			t.Errorf("%s: missing %q", name, w)
		}
	}
}

func TestSetlistsTemplate(t *testing.T) {
	artist := model.Artist{Model: gorm.Model{ID: 191}, Name: "Iron Maiden"}
	upcoming := Show{ID: "upcoming", Date: time.Now(), Venue: "Next Arena", City: "Denver"}
	v := &setlistsPage{
		Artist: artist,
		Setlists: &Setlists{Artist: artist, Page: 2, Pages: 3, Total: 58,
			URL:   "https://www.setlist.fm/setlists/iron-maiden-3bd6803c.html",
			Shows: []Show{upcoming, showView(testSetlistTracks())}},
		City:   "Tampa",
		Search: true,
		Newer:  "/artists/191/setlists?city=Tampa",
		Older:  "/artists/191/setlists?city=Tampa&p=3",
	}
	body := renderPage(t, "setlists.html", v)
	expectContains(t, "setlists", body,
		`href="/setlists/23be88f3"`, "Oct 27, 2022", "Amalie Arena",
		"Tampa, FL, US", "Legacy of the Beast", "2 of 3", "No songs yet",
		`value="Tampa"`, "Page 2 of 3", "Clear", "/artists/191/tour",
		`href="https://www.setlist.fm/setlists/iron-maiden-3bd6803c.html"`, "Iron Maiden setlists on setlist.fm")

	v = &setlistsPage{Artist: artist, Error: setlistUnavailable}
	expectContains(t, "setlists error", renderPage(t, "setlists.html", v), setlistUnavailable,
		`href="https://www.setlist.fm"`)

	v = &setlistsPage{Artist: artist, Setlists: &Setlists{Artist: artist}, Search: true}
	expectContains(t, "setlists empty", renderPage(t, "setlists.html", v), "No shows found.")
}

func TestSetlistTemplate(t *testing.T) {
	ctx := NewTestContext(t)
	st := testSetlistTracks()
	st.Artist = model.Artist{Model: gorm.Model{ID: 191}, Name: "Iron Maiden"}
	st.Songs[1].Cover = "UFO"
	body := renderPage(t, "setlist.html", SetlistView(ctx, st))
	expectContains(t, "setlist", body,
		"<h1>Amalie Arena</h1>", "Thu, Oct 27, 2022", `data-list-ref="/music/setlists/23be88f3"`,
		"2 of 3 songs in the library", "Encore", "Not in library", "Tape", "UFO cover",
		"Test Artist setlist on setlist.fm")
	if !regexp.MustCompile(`<span class="num">3</span>`).MatchString(body) {
		t.Error("expected encore song numbered 3")
	}
	// one data-track row per playlist entry: tape is left out
	if n := strings.Count(body, "data-track"); n != len(st.Tracks(false)) {
		t.Errorf("expected %d track rows, got %d", len(st.Tracks(false)), n)
	}

	st.Songs = nil
	expectContains(t, "setlist no songs", renderPage(t, "setlist.html", SetlistView(ctx, st)),
		"No songs have been added")
}

func TestTourTemplate(t *testing.T) {
	ctx := NewTestContext(t)
	artist := model.Artist{Model: gorm.Model{ID: 191}, Name: "Iron Maiden"}
	tour := music.TourSetlist{SetlistTracks: testSetlistTracks(), Tour: "Legacy of the Beast", Shows: 20,
		First: time.Date(2022, 9, 19, 0, 0, 0, 0, time.UTC), Last: time.Date(2022, 10, 27, 0, 0, 0, 0, time.UTC)}
	tour.Songs[1].Plays = 18
	body := renderPage(t, "tour.html", &tourPage{Artist: artist, Tour: TourSetlistView(ctx, artist, tour)})
	expectContains(t, "tour", body,
		"Iron Maiden: Legacy of the Beast", "20 shows", "Sep 19, 2022 &ndash; Oct 27, 2022",
		`/music/artists/191/tour`, "18 shows")

	expectContains(t, "tour none", renderPage(t, "tour.html", &tourPage{Artist: artist}),
		"Iron Maiden: Tour Setlist", "No recent shows")
	expectContains(t, "tour error", renderPage(t, "tour.html", &tourPage{Artist: artist, Error: setlistUnavailable}),
		setlistUnavailable)
}

func TestSetlistPagesNotFound(t *testing.T) {
	h := pageMux(t)
	for _, url := range []string{"/artists/100/setlists", "/artists/100/tour", "/setlists/23be88f3", "/setlists/x.y"} {
		if w := getPage(h, url, nil); w.Code != http.StatusNotFound {
			t.Errorf("%s: expected 404, got %d", url, w.Code)
		}
	}
}

func TestPageLink(t *testing.T) {
	r := httptest.NewRequest("GET", "/artists/1/setlists?city=Tampa&p=2", nil)
	if l := pageLink(r, 1); l != "/artists/1/setlists?city=Tampa" {
		t.Errorf("unexpected %s", l)
	}
	if l := pageLink(r, 3); l != "/artists/1/setlists?city=Tampa&p=3" {
		t.Errorf("unexpected %s", l)
	}
	r = httptest.NewRequest("GET", "/artists/1/setlists?p=2", nil)
	if l := pageLink(r, 1); l != "/artists/1/setlists" {
		t.Errorf("unexpected %s", l)
	}
}

func TestHasSetlists(t *testing.T) {
	// the test context has no api key
	ctx := NewTestContext(t)
	if IndexView(ctx).HasSetlists {
		t.Error("expected no setlists in index without an api key")
	}
	artist := ArtistView(ctx, model.Artist{Name: "test artist", ARID: "abc"})
	if artist.HasSetlists {
		t.Error("expected no setlists for artist without an api key")
	}
	// the api has the flag in the index, not the artist
	data, err := json.Marshal(artist)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "HasSetlists") {
		t.Error("expected no HasSetlists in artist json")
	}
	data, err = json.Marshal(IndexView(ctx))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"HasSetlists":false`) {
		t.Errorf("expected HasSetlists in index json, got %s", data)
	}
}
