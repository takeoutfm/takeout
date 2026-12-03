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

package music

import (
	"errors"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"takeoutfm.dev/takeout/lib/setlist"
	. "takeoutfm.dev/takeout/model"
)

var (
	ErrArtistNoMBID = errors.New("artist has no MusicBrainz ID")
)

// SetlistSong is a song played at a show with the library tracks that match
// it. A medley can match several tracks. Tracks is empty when the song isn't
// in the library.
type SetlistSong struct {
	Name   string
	Info   string
	Tape   bool   // recorded music played at the show, such as an intro
	Cover  string // original artist when the song is a cover
	Encore int    // 0 for a main set, otherwise the encore number
	Plays  int    // for a tour setlist, the number of shows that played it
	Tracks []Track
}

func (s SetlistSong) Matched() bool {
	return len(s.Tracks) > 0
}

// SetlistTracks is a setlist with its songs matched to library tracks.
// Artist is the library artist who performed, or empty when the artist isn't
// in the library.
type SetlistTracks struct {
	Setlist setlist.Setlist
	Artist  Artist
	Songs   []SetlistSong
}

// Total is the number of songs performed, not counting tape.
func (s SetlistTracks) Total() int {
	n := 0
	for _, song := range s.Songs {
		if !song.Tape {
			n++
		}
	}
	return n
}

// Matched is the number of performed songs, not counting tape, that are in
// the library.
func (s SetlistTracks) Matched() int {
	n := 0
	for _, song := range s.Songs {
		if !song.Tape && song.Matched() {
			n++
		}
	}
	return n
}

// Tracks returns the matched tracks in the order played. Songs played more
// than once are repeated.
func (s SetlistTracks) Tracks(includeTape bool) []Track {
	var tracks []Track
	for _, song := range s.Songs {
		if song.Tape && !includeTape {
			continue
		}
		tracks = append(tracks, song.Tracks...)
	}
	return tracks
}

// SetlistEnabled is true when a setlist.fm API key is configured.
func (m *Music) SetlistEnabled() bool {
	return m.setlist.Enabled()
}

// ArtistSetlists returns one page of an artist's setlists, newest first.
// Pages start at 1.
func (m *Music) ArtistSetlists(a Artist, page int) (setlist.SetlistPage, error) {
	if a.ARID == "" {
		return setlist.SetlistPage{}, ErrArtistNoMBID
	}
	result, err := m.setlist.ArtistSetlists(a.ARID, page)
	if err == nil {
		m.cacheSetlists(result.Setlist)
	}
	return result, err
}

// SearchArtistSetlists returns one page of an artist's setlists that match
// the query, such as a date, year, city, venue or tour. Pages start at 1.
func (m *Music) SearchArtistSetlists(a Artist, q setlist.Query, page int) (setlist.SetlistPage, error) {
	if a.ARID == "" {
		return setlist.SetlistPage{}, ErrArtistNoMBID
	}
	q.ArtistMbid = a.ARID
	result, err := m.setlist.Search(q, page)
	if err == nil {
		m.cacheSetlists(result.Setlist)
	}
	return result, err
}

// Setlist returns a setlist by its setlist.fm id. A setlist received
// within the cache age, such as from a page of shows, is used without
// asking setlist.fm.
func (m *Music) Setlist(id string) (setlist.Setlist, error) {
	if s, ok := m.cachedSetlist(id); ok {
		return s, nil
	}
	s, err := m.setlist.Setlist(id)
	if err == nil {
		m.cacheSetlists([]setlist.Setlist{s})
	}
	return s, err
}

// SetlistTracks matches each song in the setlist to tracks in the library.
func (m *Music) SetlistTracks(s setlist.Setlist) SetlistTracks {
	return newSetlistMatcher(m).match(s)
}

// SetlistsTracks matches several setlists, such as a page of shows, loading
// each artist's tracks only once.
func (m *Music) SetlistsTracks(list []setlist.Setlist) []SetlistTracks {
	matcher := newSetlistMatcher(m)
	result := make([]SetlistTracks, len(list))
	for i := range list {
		result[i] = matcher.match(list[i])
	}
	return result
}

// setlistMatcher builds title indexes for each artist in a setlist once.
type setlistMatcher struct {
	m       *Music
	artists map[string]Artist
	indexes map[string]*titleIndex
}

func newSetlistMatcher(m *Music) *setlistMatcher {
	return &setlistMatcher{
		m:       m,
		artists: make(map[string]Artist),
		indexes: make(map[string]*titleIndex),
	}
}

func (sm *setlistMatcher) match(s setlist.Setlist) SetlistTracks {
	performer := sm.artist(s.Artist)
	result := SetlistTracks{Setlist: s, Artist: sm.libraryArtist(s.Artist)}
	for _, set := range s.Sets.Set {
		for _, song := range set.Songs {
			ss := SetlistSong{
				Name:   song.Name,
				Info:   song.Info,
				Tape:   song.Tape,
				Encore: set.Encore,
			}
			// try the performer's own recording first, then the original
			indexes := []*titleIndex{performer}
			if song.Cover != nil {
				ss.Cover = song.Cover.Name
				indexes = append(indexes, sm.artist(*song.Cover))
			}
			ss.Tracks = matchSong(song.Name, indexes)
			result.Songs = append(result.Songs, ss)
		}
	}
	return result
}

// artist returns the title index for a setlist.fm artist, finding the library
// artist by MusicBrainz ID and then by name. Artists not in the library have
// an empty index.
func (sm *setlistMatcher) artist(a setlist.Artist) *titleIndex {
	key := a.Mbid + "/" + a.Name
	if idx, ok := sm.indexes[key]; ok {
		return idx
	}
	var tracks []Track
	if artist := sm.libraryArtist(a); artist.Name != "" {
		tracks = sm.m.artistTracks(artist.Name)
	}
	idx := newTitleIndex(tracks)
	sm.indexes[key] = idx
	return idx
}

func (sm *setlistMatcher) libraryArtist(a setlist.Artist) Artist {
	key := a.Mbid + "/" + a.Name
	if artist, ok := sm.artists[key]; ok {
		return artist
	}
	var artist Artist
	if a.Mbid != "" {
		artists := sm.m.artistsByMBID([]string{a.Mbid})
		if len(artists) > 0 {
			artist = artists[0]
		}
	}
	if artist.Name == "" && a.Name != "" {
		if found, err := sm.m.Artist(a.Name); err == nil {
			artist = found
		}
	}
	sm.artists[key] = artist
	return artist
}

// matchSong finds tracks for a song name using each index in order. A name
// that doesn't match as a whole is tried as a medley of songs separated by
// slashes, keeping the parts that match.
func matchSong(name string, indexes []*titleIndex) []Track {
	if t, ok := lookupTitle(name, indexes); ok {
		return []Track{t}
	}
	if !strings.Contains(name, "/") {
		return nil
	}
	var tracks []Track
	for _, part := range strings.Split(name, "/") {
		if t, ok := lookupTitle(part, indexes); ok {
			tracks = append(tracks, t)
		}
	}
	return tracks
}

func lookupTitle(name string, indexes []*titleIndex) (Track, bool) {
	for _, idx := range indexes {
		if t, ok := idx.lookup(name); ok {
			return t, true
		}
	}
	return Track{}, false
}

// titleIndex maps normalized titles to an artist's preferred track for that
// title. Exact titles are kept apart from loose ones, with version details
// like "(Live)" or "- 2015 Remaster" removed, so "Aces High" finds the studio
// "Aces High" before "Aces High (Live)".
type titleIndex struct {
	exact map[string]Track
	loose map[string]Track
}

func newTitleIndex(tracks []Track) *titleIndex {
	idx := &titleIndex{
		exact: make(map[string]Track),
		loose: make(map[string]Track),
	}
	for _, t := range tracks {
		addPreferred(idx.exact, normalizeTitle(t.Title), t)
		addPreferred(idx.loose, normalizeTitle(baseTitle(t.Title)), t)
	}
	return idx
}

func (idx *titleIndex) lookup(name string) (Track, bool) {
	exact := normalizeTitle(name)
	if exact == "" {
		return Track{}, false
	}
	if t, ok := idx.exact[exact]; ok {
		return t, true
	}
	loose := normalizeTitle(baseTitle(name))
	if t, ok := idx.exact[loose]; ok {
		return t, true
	}
	if t, ok := idx.loose[loose]; ok {
		return t, true
	}
	return Track{}, false
}

func addPreferred(m map[string]Track, key string, t Track) {
	if key == "" {
		return
	}
	if cur, ok := m[key]; !ok || preferTrack(t, cur) {
		m[key] = t
	}
}

// preferTrack is true when a is a better choice than b: the earliest release,
// which is usually the original studio recording.
func preferTrack(a, b Track) bool {
	if a.Date != b.Date {
		if a.Date == "" || b.Date == "" {
			return b.Date == ""
		}
		return a.Date < b.Date
	}
	return a.ID < b.ID
}

// baseTitle removes version details: anything in parentheses or brackets and
// anything after " - ", as in "Run to the Hills - 2015 Remaster".
func baseTitle(title string) string {
	if i := strings.Index(title, " - "); i > 0 {
		title = title[:i]
	}
	var b strings.Builder
	depth := 0
	for _, r := range title {
		switch r {
		case '(', '[':
			depth++
		case ')', ']':
			if depth > 0 {
				depth--
			}
		default:
			if depth == 0 {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

// foldLetters are letters that compatibility decomposition leaves alone,
// spelled the way they're usually written without them. Latin phi becomes
// Greek phi, which is what "ϕ" decomposes to.
var foldLetters = map[rune]string{
	'ß': "ss",
	'ø': "o",
	'æ': "ae",
	'œ': "oe",
	'ł': "l",
	'đ': "d",
	'ð': "d",
	'þ': "th",
	'ı': "i",
	'ɸ': "φ",
}

// normalizeTitle lowercases a title, spells out "&", drops apostrophes and
// accents, and turns other punctuation into single spaces so "Don't Stop Me
// Now!" and "dont stop me now" are the same, as are "Electric Café" and
// "Electric Cafe". Compatibility decomposition also folds look-alike forms
// such as ligatures, full-width letters and the phi symbol "ϕ".
func normalizeTitle(title string) string {
	title = strings.ReplaceAll(title, "&", " and ")
	title = norm.NFKD.String(strings.ToLower(title))
	var b strings.Builder
	space := false
	letter := func(s string) {
		if space && b.Len() > 0 {
			b.WriteRune(' ')
		}
		space = false
		b.WriteString(s)
	}
	for _, r := range title {
		switch {
		case r == '\'' || r == '’' || r == '`':
			// drop
		case unicode.Is(unicode.Mn, r):
			// drop accents left by decomposition
		case foldLetters[r] != "":
			letter(foldLetters[r])
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			letter(string(r))
		default:
			space = true
		}
	}
	return b.String()
}
