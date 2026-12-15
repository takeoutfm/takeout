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
	"bytes"
	"compress/gzip"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"takeoutfm.dev/takeout/lib/gorm"
	"takeoutfm.dev/takeout/model"
	"takeoutfm.dev/takeout/view"
)

// pageMux serves all pages with the test context, without auth.
func pageMux(t *testing.T) http.Handler {
	ctx := NewTestContext(t)
	mux := http.NewServeMux()
	for pattern, p := range pages {
		h := pageHandler(p)
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			h(w, withContext(r, ctx))
		})
	}
	return mux
}

func getPage(h http.Handler, url string, header map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", url, nil)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func vary(w *httptest.ResponseRecorder) string {
	return strings.Join(w.Header().Values("Vary"), ", ")
}

var listPages = []string{
	"/", "/search?q=jazz", "/artists", "/radio", "/playlists",
	"/recently-added", "/new-releases", "/favorites",
	"/movies", "/movie-genres/Drama", "/movie-keywords/heist", "/profiles/1",
	"/tv", "/podcasts", "/activity", "/activity/lastweek",
}

func TestPagesFull(t *testing.T) {
	h := pageMux(t)
	for _, url := range listPages {
		w := getPage(h, url, nil)
		body := w.Body.String()
		if w.Code != http.StatusOK {
			t.Errorf("%s: code %d", url, w.Code)
			continue
		}
		if !strings.HasPrefix(body, "<!DOCTYPE html>") || !strings.Contains(body, `<div class="page" data-title=`) {
			t.Errorf("%s: not a full page", url)
		}
		if !strings.Contains(vary(w), HeaderFragment) ||
			w.Header().Get("Cache-Control") != "private, no-cache" {
			t.Errorf("%s: headers %v", url, w.Header())
		}
	}
}

func TestPagesFragment(t *testing.T) {
	h := pageMux(t)
	for _, url := range listPages {
		w := getPage(h, url, map[string]string{HeaderFragment: "1"})
		body := w.Body.String()
		if w.Code != http.StatusOK {
			t.Errorf("%s: code %d", url, w.Code)
			continue
		}
		if !strings.HasPrefix(body, `<div class="page" data-title=`) || strings.Contains(body, "<html") {
			t.Errorf("%s: not a fragment: %.80q", url, body)
		}
	}
}

func TestPageTitle(t *testing.T) {
	h := pageMux(t)
	w := getPage(h, "/artists", nil)
	if !strings.Contains(w.Body.String(), "<title>Artists - TakeoutFM</title>") {
		t.Error("artists title")
	}
	w = getPage(h, "/", map[string]string{HeaderFragment: "1"})
	if !strings.Contains(w.Body.String(), `data-title="TakeoutFM"`) {
		t.Error("home title")
	}
}

func TestPageSection(t *testing.T) {
	h := pageMux(t)
	// the test library is empty, so only the sections every user has show
	w := getPage(h, "/activity/lastweek", nil)
	body := w.Body.String()
	if !strings.Contains(body, `data-section="activity" aria-current="page"`) {
		t.Error("activity not current in the sidebar")
	}
	if n := len(regexp.MustCompile(`<a class="side"[^>]*aria-current="page"`).FindAllString(body, -1)); n != 1 {
		t.Error("expected exactly one current sidebar item")
	}
	w = getPage(h, "/favorites", map[string]string{HeaderFragment: "1"})
	if !strings.Contains(w.Body.String(), `data-section="favorites"`) {
		t.Error("fragment without its section")
	}
}

func TestPageEscaping(t *testing.T) {
	h := pageMux(t)
	w := getPage(h, "/search?q=%3Cscript%3Ealert(1)%3C%2Fscript%3E", nil)
	body := w.Body.String()
	if strings.Contains(body, "<script>alert") {
		t.Fatal("query not escaped")
	}
	if !strings.Contains(body, "&lt;script&gt;alert(1)&lt;/script&gt; - TakeoutFM") {
		t.Fatal("expected escaped title")
	}
}

func TestPagesNotFound(t *testing.T) {
	h := pageMux(t)
	for _, url := range []string{
		"/artists/999999", "/artists/x", "/artists/0", "/artists/999999/popular",
		"/artists/999999/singles", "/artists/999999/want", "/releases/999999",
		"/movies/999999", "/tv/series/999999", "/tv/episodes/999999",
		"/series/999999", "/episodes/999999",
		"/v", "/v?release=1", "/nope", "/movies/1/watch",
	} {
		if w := getPage(h, url, nil); w.Code != http.StatusNotFound {
			t.Errorf("%s: code %d", url, w.Code)
		}
	}
}

// TestPageTemplates renders the pages that need an id, which the empty
// test library can't serve.
func TestPageTemplates(t *testing.T) {
	ctx := NewTestContext(t)
	artist := model.Artist{Name: "test artist"}
	views := map[string]any{
		"artist.html":    ArtistView(ctx, artist),
		"popular.html":   PopularView(ctx, artist),
		"singles.html":   SinglesView(ctx, artist),
		"want.html":      WantListView(ctx, artist),
		"release.html":   ReleaseView(ctx, model.Release{Name: "test release"}),
		"movie.html":     MovieView(ctx, model.Movie{Title: "test movie"}),
		"tvseries.html":  TVSeriesView(ctx, model.TVSeries{Name: "test series"}),
		"tvepisode.html": TVEpisodeView(ctx, model.TVEpisode{Name: "test episode"}),
		"series.html":    SeriesView(ctx, model.Series{Title: "test series"}),
		"episode.html":   EpisodeView(ctx, model.Episode{Title: "test episode"}),
	}
	tmpl := ctx.Template()
	for name, v := range views {
		var buf bytes.Buffer
		if err := tmpl.ExecuteTemplate(&buf, name, v); err != nil {
			t.Errorf("%s: %s", name, err)
		}
	}
	for _, p := range pages {
		if tmpl.Lookup(p.temp) == nil {
			t.Errorf("missing template %s", p.temp)
		}
	}
}

func TestCompilationTemplateFuncs(t *testing.T) {
	funcs := doFuncMap()
	discsref := funcs["discsref"].(func(model.Release, int, int) string)
	r := model.Release{Model: gorm.Model{ID: 7}}
	if got := discsref(r, 2, 1); got != "/music/releases/7/discs/2/tracks" {
		t.Errorf("one disc: %s", got)
	}
	if got := discsref(r, 7, 2); got != "/music/releases/7/discs/7-8/tracks" {
		t.Errorf("two discs: %s", got)
	}

	discalbum := funcs["discalbum"].(func([]view.CompilationAlbum, int) *view.CompilationAlbum)
	albums := []view.CompilationAlbum{{Disc: 2, DiscCount: 1}, {Disc: 7, DiscCount: 2}}
	for disc, want := range map[int]int{1: 0, 2: 2, 3: 0, 7: 7, 8: 7, 9: 0} {
		a := discalbum(albums, disc)
		if (a == nil && want != 0) || (a != nil && a.Disc != want) {
			t.Errorf("disc %d: got %v, want album at %d", disc, a, want)
		}
	}

	albumcover := funcs["albumcover"].(func(view.CompilationAlbum, model.Release) string)
	comp := model.Release{REID: "comp", Artwork: true, FrontArtwork: true}
	with := view.CompilationAlbum{Release: model.Release{REID: "tyr", Artwork: true, FrontArtwork: true}}
	without := view.CompilationAlbum{Release: model.Release{REID: "tyr"}}
	if got := albumcover(with, comp); got != "/img/mb/re/tyr/front" {
		t.Errorf("album cover: %s", got)
	}
	if got := albumcover(without, comp); got != "/img/mb/re/comp/front" {
		t.Errorf("compilation cover: %s", got)
	}
}

// A compilation with albums: an Albums row, and a track list per album (or
// per disc that isn't one), each playing its own discs.
func TestCompilationReleaseTemplate(t *testing.T) {
	ctx := NewTestContext(t)
	comp := model.Release{Model: gorm.Model{ID: 9}, Name: "Legacy", DiscCount: 5, SecondaryType: "Compilation"}
	track := func(disc, num int, media string) model.Track {
		return model.Track{Model: gorm.Model{ID: uint(disc*100 + num)}, DiscNum: disc, TrackNum: num,
			Title: "t", MediaTitle: media}
	}
	year := func(y int) time.Time { return time.Date(y, 1, 1, 0, 0, 0, 0, time.UTC) }
	v := &view.Release{
		Release: comp,
		Tracks: []model.Track{
			track(1, 1, "Eagles"), track(1, 2, "Eagles"),
			track(2, 1, "Long Road Out of Eden CD1"), track(3, 1, "Long Road Out of Eden CD2"),
			track(4, 1, "Singles and B-Sides"),
			track(5, 1, "Live at the Forum"),
		},
		Albums: []view.CompilationAlbum{
			{Disc: 1, DiscCount: 1, Release: model.Release{Name: "Eagles", Date: year(1972)}},
			{Disc: 2, DiscCount: 2, Release: model.Release{Name: "Long Road Out of Eden", Date: year(2007)}},
			{Disc: 5, DiscCount: 1, Release: model.Release{Name: "Hotel California", Date: year(1976)}},
		},
	}
	var buf bytes.Buffer
	if err := ctx.Template().ExecuteTemplate(&buf, "release.html", v); err != nil {
		t.Fatal(err)
	}
	html := buf.String()
	matches := func(re string) string {
		var all []string
		for _, m := range regexp.MustCompile(re).FindAllStringSubmatch(html, -1) {
			all = append(all, m[1])
		}
		return strings.Join(all, " ")
	}
	// a list per album, or per disc that isn't one
	if got, want := matches(`<ol class="tracks" data-list-ref="([^"]+)">`),
		"/music/releases/9/discs/1/tracks /music/releases/9/discs/2-3/tracks "+
			"/music/releases/9/discs/4/tracks /music/releases/9/discs/5/tracks"; got != want {
		t.Errorf("lists %s, want %s", got, want)
	}
	if strings.Count(html, "<ol") != strings.Count(html, "</ol>") {
		t.Error("unbalanced lists")
	}
	// each tile opens its album's page
	if got, want := matches(`<a class="tile" href="([^"]+)"`),
		"/releases/9/discs/1 /releases/9/discs/2 /releases/9/discs/5"; got != want {
		t.Errorf("tiles %s, want %s", got, want)
	}
	// a disc titled with its album says it in the heading
	for _, heading := range []string{
		"Disc 1: Eagles &middot; 1972",
		"Disc 2: Long Road Out of Eden CD1 &middot; disc 1 of 2",
		"Disc 3: Long Road Out of Eden CD2 &middot; disc 2 of 2",
		"Disc 5: Live at the Forum<",
	} {
		if !strings.Contains(html, heading) {
			t.Errorf("expect heading %q", heading)
		}
	}
	// only a differently titled disc has the album's line
	if got := matches(`<span class="name">([^<]+)</span>`); got != "Hotel California &middot; 1976" {
		t.Errorf("album lines %q", got)
	}
	// Play disc only on the disc outside every album; Play, Shuffle and Add
	// to queue only for the whole compilation
	if got := matches(`data-ref="([^"]+)" title="Play disc`); got != "/music/releases/9/discs/4/tracks" {
		t.Errorf("play disc %s", got)
	}
	if strings.Count(html, "data-shuffle") != 1 {
		t.Error("expect one Shuffle, the compilation's")
	}
}

func TestCompilationAlbumTemplate(t *testing.T) {
	ctx := NewTestContext(t)
	page := &compilationAlbumPage{
		Compilation: model.Release{Model: gorm.Model{ID: 9}, Name: "Legacy", DiscCount: 5, SecondaryType: "Compilation"},
		Artist:      model.Artist{Model: gorm.Model{ID: 3}, Name: "Eagles"},
		Album:       &view.CompilationAlbum{Disc: 2, DiscCount: 2, Release: model.Release{Name: "Long Road Out of Eden"}},
		Tracks: []model.Track{
			{Model: gorm.Model{ID: 201}, DiscNum: 2, TrackNum: 1, Title: "a", MediaTitle: "Long Road Out of Eden CD1"},
			{Model: gorm.Model{ID: 301}, DiscNum: 3, TrackNum: 1, Title: "b", MediaTitle: "Bonus"},
		},
	}
	var buf bytes.Buffer
	if err := ctx.Template().ExecuteTemplate(&buf, "compilation-album.html", page); err != nil {
		t.Fatal(err)
	}
	html := buf.String()
	ref := `data-ref="/music/releases/9/discs/2-3/tracks"`
	if strings.Count(html, ref) != 3 || !strings.Contains(html, `data-list-ref="/music/releases/9/discs/2-3/tracks"`) {
		t.Error("expect Play, Shuffle, Add to queue and the list on the album's discs")
	}
	if !strings.Contains(html, `<h1>Long Road Out of Eden</h1>`) || !strings.Contains(html, `From <a href="/releases/9">Legacy</a>`) {
		t.Error("expect the album's name and From the compilation")
	}
	if !strings.Contains(html, "Disc 1 of 2</li>") || !strings.Contains(html, "Disc 2 of 2: Bonus</li>") {
		t.Error("expect the album's disc headings")
	}
}

func TestNamesAlbum(t *testing.T) {
	for _, c := range []struct {
		disc, album string
		want        bool
	}{
		{"", "Tyr", true},
		{"  ", "Tyr", true},
		{"Tyr", "TYR", true},
		{"Tyr (2024 remaster)", "Tyr", true},
		{"Desperado [Remastered]", "Desperado", true},
		{"Long Road Out of Eden CD1", "Long Road Out of Eden", true},
		{"Long Road Out of Eden - Disc 2", "Long Road Out of Eden", true},
		{"Hotel  California (Live) CD2", "Hotel California", true},
		{"Live at the Forum", "Hotel California", false},
		{"Singles and B-Sides", "Eagles", false},
	} {
		if got := namesAlbum(c.disc, c.album); got != c.want {
			t.Errorf("namesAlbum(%q, %q) = %v", c.disc, c.album, got)
		}
	}
}

func TestAlbumAtAndTracks(t *testing.T) {
	albums := []view.CompilationAlbum{{Disc: 1, DiscCount: 1}, {Disc: 2, DiscCount: 2}}
	if albumAt(albums, 3) != nil || albumAt(nil, 1) != nil {
		t.Error("only an album's first disc opens it")
	}
	a := albumAt(albums, 2)
	if a == nil || a.DiscCount != 2 {
		t.Fatalf("album at 2: %v", a)
	}
	var tracks []model.Track
	for disc := 1; disc <= 4; disc++ {
		tracks = append(tracks, model.Track{DiscNum: disc})
	}
	got := albumTracks(a, tracks)
	if len(got) != 2 || got[0].DiscNum != 2 || got[1].DiscNum != 3 {
		t.Errorf("album tracks %v", got)
	}
}

func TestPageGzip(t *testing.T) {
	h := pageMux(t)
	w := getPage(h, "/", map[string]string{"Accept-Encoding": "gzip"})
	if w.Header().Get("Content-Encoding") != "gzip" || !strings.Contains(vary(w), "Accept-Encoding") {
		t.Fatalf("expected gzip: %v", w.Header())
	}
	zr, err := gzip.NewReader(w.Body)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(zr)
	if !strings.HasPrefix(string(body), "<!DOCTYPE html>") {
		t.Fatal("gzip body")
	}
}

func TestPageLinks(t *testing.T) {
	funcs := doFuncMap()
	link := funcs["link"].(func(any) string)
	cases := map[string]any{
		"/artists/1":     model.Artist{Model: gorm.Model{ID: 1}},
		"/releases/2":    model.Release{Model: gorm.Model{ID: 2}},
		"/movies/3":      model.Movie{Model: gorm.Model{ID: 3}},
		"/tv/series/4":   model.TVSeries{Model: gorm.Model{ID: 4}},
		"/tv/episodes/5": model.TVEpisode{Model: gorm.Model{ID: 5}},
		"/series/6":      model.Series{Model: gorm.Model{ID: 6}},
		"/episodes/7":    model.Episode{Model: gorm.Model{ID: 7}},
	}
	for want, o := range cases {
		if got := link(o); got != want {
			t.Errorf("link %T = %s, want %s", o, got, want)
		}
	}
}

// TestTemplatesNoSelfClosing catches <div/> and the like: HTML has no
// self-closing tags, so the browser leaves the element open and the rest of
// the layout (the player too) ends up inside the page.
func TestTemplatesNoSelfClosing(t *testing.T) {
	selfClosing := regexp.MustCompile(`<(a|div|p|span|section|main|table|tr|td|h[1-6]|ul|li|canvas|audio|video|form|label)\b[^>]*/>`)
	err := fs.WalkDir(resTemplates, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".html") {
			return err
		}
		b, err := fs.ReadFile(resTemplates, p)
		if err != nil {
			return err
		}
		for _, m := range selfClosing.FindAll(b, -1) {
			t.Errorf("%s: %s", p, m)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestLargeImages(t *testing.T) {
	funcs := doFuncMap()
	poster := funcs["poster_large"].(func(any) string)
	profile := funcs["profile_large"].(func(any) string)
	cases := map[string]string{
		poster(model.Movie{PosterPath: "/m.jpg"}):       "/img/tm/w780/m.jpg",
		poster(model.TVSeries{PosterPath: "/s.jpg"}):    "/img/tm/w780/s.jpg",
		profile(model.Person{ProfilePath: "/p.jpg"}):    "/img/tm/h632/p.jpg",
		poster(model.Movie{}) + profile(model.Person{}): "",
	}
	for got, want := range cases {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
