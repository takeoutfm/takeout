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
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"takeoutfm.dev/takeout/internal/music"
	"takeoutfm.dev/takeout/lib/client"
	"takeoutfm.dev/takeout/lib/date"
	"takeoutfm.dev/takeout/lib/log"
	"takeoutfm.dev/takeout/lib/setlist"
	"takeoutfm.dev/takeout/model"
	"takeoutfm.dev/takeout/spiff"

	. "takeoutfm.dev/takeout/view"
)

const (
	// artist resources: /api/artists/{id}/setlists and /api/artists/{id}/tour
	ResSetlists = "setlists"
	ResTour     = "tour"
)

var (
	// /music/setlists/{id}
	setlistsRegexp = regexp.MustCompile(`^/music/setlists/([0-9a-f]+)$`)

	// errSetlistNotInLibrary is a setlist by an artist who isn't in the
	// library. Those aren't shown, so the server can't be used to browse
	// setlist.fm.
	errSetlistNotInLibrary = errors.New("setlist artist not in library")
)

// setlistErr reports a setlist failure. Anything that means there's nothing
// to show, such as no API key or an artist without a MusicBrainz ID, is not
// found so clients can hide setlists; setlist.fm failures are a bad gateway.
func setlistErr(w http.ResponseWriter, err error) {
	if isSetlistNotFound(err) {
		notFoundErr(w)
	} else {
		log.Printf("setlist err %s\n", err)
		handleErr(w, "setlist.fm unavailable", http.StatusBadGateway)
	}
}

// isSetlistNotFound is true for errors that mean there's nothing to show.
func isSetlistNotFound(err error) bool {
	var statusErr *client.StatusError
	return errors.Is(err, setlist.ErrNoApiKey) ||
		errors.Is(err, setlist.ErrInvalidID) ||
		errors.Is(err, errSetlistNotInLibrary) ||
		errors.Is(err, music.ErrArtistNoMBID) ||
		errors.Is(err, music.ErrNoSetlists) ||
		errors.As(err, &statusErr) && statusErr.Code == http.StatusNotFound
}

const (
	// limits on search parameters sent to setlist.fm
	setlistMaxPage    = 500 // 10,000 shows
	setlistMinYear    = 1900
	setlistMaxTextLen = 100 // city, venue and tour names
	setlistMaxCodeLen = 8   // state codes
)

// setlistQuery reads search parameters from the request. Search is false
// when there are none, meaning list the newest shows. Values that couldn't
// be real, such as a bad country code or a year in the far future, are an
// error so they're never sent to setlist.fm.
func setlistQuery(r *http.Request) (q setlist.Query, page int, search bool, err error) {
	v := r.URL.Query()
	page = 1
	if p := v.Get("p"); p != "" {
		page, err = strconv.Atoi(p)
		if err != nil || page < 1 || page > setlistMaxPage {
			return q, 0, false, ErrInvalidParameter
		}
	}
	maxYear := time.Now().Year() + 1
	if d := v.Get("date"); d != "" {
		q.Date, err = time.Parse(time.DateOnly, d)
		if err != nil || q.Date.Year() < setlistMinYear || q.Date.Year() > maxYear {
			return q, 0, false, ErrInvalidParameter
		}
	}
	if y := v.Get("year"); y != "" {
		q.Year, err = strconv.Atoi(y)
		if err != nil || q.Year < setlistMinYear || q.Year > maxYear {
			return q, 0, false, ErrInvalidParameter
		}
	}
	var ok bool
	if q.CityName, ok = searchText(v.Get("city")); !ok {
		return q, 0, false, ErrInvalidParameter
	}
	if q.VenueName, ok = searchText(v.Get("venue")); !ok {
		return q, 0, false, ErrInvalidParameter
	}
	if q.TourName, ok = searchText(v.Get("tour")); !ok {
		return q, 0, false, ErrInvalidParameter
	}
	if q.StateCode, ok = searchCode(v.Get("state"), 1, setlistMaxCodeLen); !ok {
		return q, 0, false, ErrInvalidParameter
	}
	if q.CountryCode, ok = searchCode(v.Get("country"), 2, 2); !ok {
		return q, 0, false, ErrInvalidParameter
	}
	q.CountryCode = strings.ToUpper(q.CountryCode)
	search = q != (setlist.Query{})
	return q, page, search, nil
}

// searchText trims a name to search for. It's not ok when it's too long or
// has control characters.
func searchText(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if len(s) > setlistMaxTextLen {
		return "", false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return "", false
		}
	}
	return s, true
}

// searchCode checks a state or country code: ASCII letters and digits of
// the given length. Empty is ok and means not searched.
func searchCode(s string, minLen, maxLen int) (string, bool) {
	if s == "" {
		return "", true
	}
	if len(s) < minLen || len(s) > maxLen {
		return "", false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			return "", false
		}
	}
	return s, true
}

func showView(st music.SetlistTracks) Show {
	s := st.Setlist
	return Show{
		ID:         s.Id,
		ArtistName: s.Artist.Name,
		Date:       s.EventTime(),
		Tour:       s.Tour.Name,
		Venue:      s.Venue.Name,
		City:       s.Venue.City.Name,
		State:      stateCode(s.Venue.City.StateCode),
		Country:    s.Venue.City.Country.Code,
		URL:        setlistURL(s.Url),
		Songs:      st.Total(),
		Matched:    st.Matched(),
	}
}

// stateCode keeps state codes like FL or NSW. Outside a few countries
// setlist.fm has region numbers, such as 19 for Kanagawa or E7 for
// Auckland, which mean nothing to people, so those are left out.
func stateCode(code string) string {
	for _, r := range code {
		if !unicode.IsLetter(r) {
			return ""
		}
	}
	return code
}

// setlistURL is a link from setlist.fm when it goes to setlist.fm, otherwise
// empty so pages fall back to linking the site itself.
func setlistURL(link string) string {
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "https" || u.Host != "www.setlist.fm" || u.User != nil {
		return ""
	}
	return u.String()
}

func setlistSongsView(songs []music.SetlistSong) []SetlistSong {
	result := make([]SetlistSong, len(songs))
	num := 0
	for i, s := range songs {
		if !s.Tape {
			num++
		}
		result[i] = SetlistSong{
			Name:   s.Name,
			Info:   s.Info,
			Tape:   s.Tape,
			Cover:  s.Cover,
			Encore: s.Encore,
			Plays:  s.Plays,
			Tracks: s.Tracks,
		}
		if !s.Tape {
			result[i].Num = num
		}
		if result[i].Tracks == nil {
			result[i].Tracks = []model.Track{}
		}
	}
	return result
}

func SetlistsView(ctx Context, artist model.Artist, page setlist.SetlistPage) *Setlists {
	view := &Setlists{
		Artist: artist,
		Page:   page.Page,
		Pages:  page.Pages(),
		Total:  page.Total,
		Shows:  []Show{},
	}
	for _, st := range ctx.Music().SetlistsTracks(page.Setlist) {
		view.Shows = append(view.Shows, showView(st))
		if view.URL == "" {
			view.URL = setlistURL(st.Setlist.Artist.Url)
		}
	}
	return view
}

func SetlistView(ctx Context, st music.SetlistTracks) *Setlist {
	view := &Setlist{
		Artist: st.Artist,
		Show:   showView(st),
		Info:   st.Setlist.Info,
		Songs:  setlistSongsView(st.Songs),
	}
	if st.Artist.Name != "" {
		view.Image = ctx.ArtistImage(st.Artist)
		view.Background = ctx.ArtistBackground(st.Artist)
	}
	return view
}

func TourSetlistView(ctx Context, artist model.Artist, tour music.TourSetlist) *TourSetlist {
	return &TourSetlist{
		Artist:     artist,
		Image:      ctx.ArtistImage(artist),
		Background: ctx.ArtistBackground(artist),
		Tour:       tour.Tour,
		Shows:      tour.Shows,
		First:      tour.First,
		Last:       tour.Last,
		URL:        setlistURL(tour.Setlist.Url),
		Songs:      setlistSongsView(tour.Songs),
		Total:      tour.Total(),
		Matched:    tour.Matched(),
	}
}

// setlistTitle is "Venue, City", or the artist when there's no venue.
func setlistTitle(s setlist.Setlist) string {
	var parts []string
	for _, p := range []string{s.Venue.Name, s.Venue.City.Name} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	if len(parts) == 0 {
		return s.Artist.Name
	}
	return strings.Join(parts, ", ")
}

func tourTitle(artist model.Artist, tour music.TourSetlist) string {
	if tour.Tour != "" {
		return fmt.Sprintf("%s – %s", artist.Name, tour.Tour)
	}
	return fmt.Sprintf("%s – Tour Setlist", artist.Name)
}

func SetlistPlaylist(ctx Context, st music.SetlistTracks, path string) *spiff.Playlist {
	plist := spiff.NewPlaylist(spiff.TypeMusic)
	plist.Spiff.Location = path
	plist.Spiff.Creator = st.Setlist.Artist.Name
	plist.Spiff.Title = setlistTitle(st.Setlist)
	if st.Artist.Name != "" {
		plist.Spiff.Creator = st.Artist.Name
		plist.Spiff.Image = ctx.ArtistImage(st.Artist)
		plist.Spiff.Background = ctx.ArtistBackground(st.Artist)
	}
	plist.Spiff.Date = date.FormatJson(st.Setlist.EventTime())
	plist.Spiff.Entries = addTrackEntries(ctx, st.Tracks(false), plist.Spiff.Entries)
	return plist
}

func TourPlaylist(ctx Context, artist model.Artist, tour music.TourSetlist, path string) *spiff.Playlist {
	plist := spiff.NewPlaylist(spiff.TypeMusic)
	plist.Spiff.Location = path
	plist.Spiff.Creator = artist.Name
	plist.Spiff.Title = tourTitle(artist, tour)
	plist.Spiff.Image = ctx.ArtistImage(artist)
	plist.Spiff.Background = ctx.ArtistBackground(artist)
	plist.Spiff.Date = date.FormatJson(tour.Last)
	plist.Spiff.Entries = addTrackEntries(ctx, tour.Tracks(false), plist.Spiff.Entries)
	return plist
}

// GET /api/artists/{id}/setlists[?p=][&date=YYYY-MM-DD][&year=][&city=]
// [&state=][&country=][&venue=][&tour=]
//
// One page of the artist's shows, newest first, or the shows matching the
// search parameters.
func apiArtistSetlists(w http.ResponseWriter, r *http.Request, artist model.Artist) {
	ctx := contextValue(r)
	q, p, search, err := setlistQuery(r)
	if err != nil {
		badRequest(w, err)
		return
	}
	m := ctx.Music()
	var page setlist.SetlistPage
	if search {
		page, err = m.SearchArtistSetlists(artist, q, p)
	} else {
		page, err = m.ArtistSetlists(artist, p)
	}
	if err != nil {
		setlistErr(w, err)
		return
	}
	apiView(w, r, SetlistsView(ctx, artist, page))
}

// GET /api/artists/{id}/tour
//
// The typical setlist of the artist's current tour.
func apiArtistTour(w http.ResponseWriter, r *http.Request, artist model.Artist) {
	ctx := contextValue(r)
	tour, err := ctx.Music().TourSetlist(artist)
	if err != nil {
		setlistErr(w, err)
		return
	}
	apiView(w, r, TourSetlistView(ctx, artist, tour))
}

// GET /api/artists/{id}/tour/playlist[.xspf]
func apiArtistTourPlaylist(w http.ResponseWriter, r *http.Request, artist model.Artist) {
	ctx := contextValue(r)
	tour, err := ctx.Music().TourSetlist(artist)
	if err != nil {
		setlistErr(w, err)
		return
	}
	writePlaylist(w, r, TourPlaylist(ctx, artist, tour, r.URL.Path))
}

// GET /api/setlists/{id}
//
// The songs played at a show matched to library tracks.
func apiSetlistGet(w http.ResponseWriter, r *http.Request) {
	ctx := contextValue(r)
	st, err := findSetlist(ctx, r.PathValue(ParamID))
	if err != nil {
		setlistErr(w, err)
		return
	}
	apiView(w, r, SetlistView(ctx, st))
}

// GET /api/setlists/{id}/playlist[.xspf]
func apiSetlistGetPlaylist(w http.ResponseWriter, r *http.Request) {
	ctx := contextValue(r)
	st, err := findSetlist(ctx, r.PathValue(ParamID))
	if err != nil {
		setlistErr(w, err)
		return
	}
	writePlaylist(w, r, SetlistPlaylist(ctx, st, r.URL.Path))
}

// findSetlist gets a setlist and matches it to the library. Malformed ids
// are refused before setlist.fm is asked, and setlists by artists not in the
// library are not found.
func findSetlist(ctx Context, id string) (music.SetlistTracks, error) {
	if !setlist.ValidID(id) {
		return music.SetlistTracks{}, setlist.ErrInvalidID
	}
	m := ctx.Music()
	s, err := m.Setlist(id)
	if err != nil {
		return music.SetlistTracks{}, err
	}
	st := m.SetlistTracks(s)
	if st.Artist.Name == "" {
		return music.SetlistTracks{}, errSetlistNotInLibrary
	}
	return st, nil
}

// /music/setlists/{id}
func resolveSetlistRef(ctx Context, id string, entries []spiff.Entry) ([]spiff.Entry, error) {
	st, err := findSetlist(ctx, id)
	if err != nil {
		return entries, err
	}
	return addTrackEntries(ctx, st.Tracks(false), entries), nil
}

// /music/artists/{id}/tour
func resolveArtistTourRef(ctx Context, artist model.Artist, entries []spiff.Entry) ([]spiff.Entry, error) {
	tour, err := ctx.Music().TourSetlist(artist)
	if err != nil {
		return entries, err
	}
	return addTrackEntries(ctx, tour.Tracks(false), entries), nil
}

// Web UI pages.

const setlistUnavailable = "Setlists are unavailable right now. Try again later."

// setlistsPage is the artist's shows (setlists.html), with the search form's
// values and links to the newer and older pages. Setlists is nil when
// setlist.fm couldn't be reached.
type setlistsPage struct {
	Artist   model.Artist
	Setlists *Setlists
	City     string
	Year     string
	Venue    string
	Date     string
	Search   bool
	Newer    string
	Older    string
	Error    string
}

// tourPage is the typical tour setlist (tour.html). Tour is nil when
// setlist.fm couldn't be reached.
type tourPage struct {
	Artist model.Artist
	Tour   *TourSetlist
	Error  string
}

// pageLink is the request's page with p set, or the first page without p.
func pageLink(r *http.Request, page int) string {
	v := r.URL.Query()
	if page <= 1 {
		v.Del("p")
	} else {
		v.Set("p", strconv.Itoa(page))
	}
	if len(v) == 0 {
		return r.URL.Path
	}
	return r.URL.Path + "?" + v.Encode()
}

// GET /artists/{id}/setlists
func setlistsPageView(ctx Context, r *http.Request) (any, string, error) {
	artist, err := lookupArtist(ctx, r)
	if err != nil {
		return nil, "", err
	}
	if artist.ARID == "" || !ctx.Music().SetlistEnabled() {
		return nil, "", ErrNotFound
	}
	q, p, search, err := setlistQuery(r)
	if err != nil {
		return nil, "", ErrNotFound
	}
	v := r.URL.Query()
	view := &setlistsPage{
		Artist: artist,
		City:   v.Get("city"),
		Year:   v.Get("year"),
		Venue:  v.Get("venue"),
		Date:   v.Get("date"),
		Search: search,
	}
	title := artist.Name + " Setlists"

	m := ctx.Music()
	var page setlist.SetlistPage
	if search {
		page, err = m.SearchArtistSetlists(artist, q, p)
	} else {
		page, err = m.ArtistSetlists(artist, p)
	}
	if err != nil && !isSetlistNotFound(err) {
		log.Printf("setlist err %s\n", err)
		view.Error = setlistUnavailable
		return view, title, nil
	}
	view.Setlists = SetlistsView(ctx, artist, page)
	if p > 1 {
		view.Newer = pageLink(r, p-1)
	}
	if p < page.Pages() {
		view.Older = pageLink(r, p+1)
	}
	return view, title, nil
}

// GET /artists/{id}/tour
func tourPageView(ctx Context, r *http.Request) (any, string, error) {
	artist, err := lookupArtist(ctx, r)
	if err != nil {
		return nil, "", err
	}
	if artist.ARID == "" || !ctx.Music().SetlistEnabled() {
		return nil, "", ErrNotFound
	}
	view := &tourPage{Artist: artist}
	title := artist.Name + " Tour Setlist"
	tour, err := ctx.Music().TourSetlist(artist)
	switch {
	case errors.Is(err, music.ErrNoSetlists):
		// no recent shows; the page says so
	case err != nil && isSetlistNotFound(err):
		return nil, "", ErrNotFound
	case err != nil:
		log.Printf("setlist err %s\n", err)
		view.Error = setlistUnavailable
	default:
		view.Tour = TourSetlistView(ctx, artist, tour)
	}
	return view, title, nil
}

// GET /setlists/{id}
func setlistPageView(ctx Context, r *http.Request) (any, string, error) {
	st, err := findSetlist(ctx, r.PathValue(ParamID))
	if err != nil {
		if isSetlistNotFound(err) {
			return nil, "", ErrNotFound
		}
		return nil, "", err
	}
	view := SetlistView(ctx, st)
	title := fmt.Sprintf("%s at %s", view.Show.ArtistName, setlistTitle(st.Setlist))
	return view, title, nil
}
