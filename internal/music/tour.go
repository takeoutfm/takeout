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
	"sort"
	"time"

	"takeoutfm.dev/takeout/lib/setlist"
	. "takeoutfm.dev/takeout/model"
)

const (
	tourMaxShows = 20
	tourMaxPages = 2
)

var (
	ErrNoSetlists = errors.New("no recent setlists")
)

// TourSetlist is the typical setlist for an artist's current tour, built from
// their most recent shows. Each song's Plays is the number of those shows
// that played it.
type TourSetlist struct {
	SetlistTracks
	Tour  string
	Shows int       // number of shows the setlist is based on
	First time.Time // date of the oldest show used
	Last  time.Time // date of the newest show used
}

// TourSetlist builds the typical setlist from the artist's most recent shows
// on the same tour. Upcoming shows without songs are skipped.
func (m *Music) TourSetlist(a Artist) (TourSetlist, error) {
	if a.ARID == "" {
		return TourSetlist{}, ErrArtistNoMBID
	}
	shows, err := m.recentTourShows(a.ARID)
	if err != nil {
		return TourSetlist{}, err
	}
	if len(shows) == 0 {
		return TourSetlist{}, ErrNoSetlists
	}

	typical, plays := typicalSetlist(shows)
	result := TourSetlist{
		SetlistTracks: m.SetlistTracks(typical),
		Tour:          typical.Tour.Name,
		Shows:         len(shows),
		First:         shows[len(shows)-1].EventTime(),
		Last:          shows[0].EventTime(),
	}
	for i := range result.Songs {
		result.Songs[i].Plays = plays[i]
	}
	return result, nil
}

// recentTourShows returns the newest shows with songs, up to tourMaxShows,
// that share the newest show's tour.
func (m *Music) recentTourShows(arid string) ([]setlist.Setlist, error) {
	var shows []setlist.Setlist
	var tour string
	for page := 1; page <= tourMaxPages; page++ {
		result, err := m.setlist.ArtistSetlists(arid, page)
		if err != nil {
			return nil, err
		}
		m.cacheSetlists(result.Setlist)
		for _, s := range result.Setlist {
			if len(performedSongs(s)) == 0 {
				// upcoming, or nobody has added the songs yet
				continue
			}
			if len(shows) == 0 {
				tour = s.Tour.Name
			} else if s.Tour.Name != tour {
				return shows, nil
			}
			shows = append(shows, s)
			if len(shows) == tourMaxShows {
				return shows, nil
			}
		}
		if page >= result.Pages() {
			break
		}
	}
	return shows, nil
}

type performedSong struct {
	setlist.Song
	encore bool
}

// performedSongs returns the songs the artist played, without tape and
// unnamed songs.
func performedSongs(s setlist.Setlist) []performedSong {
	var songs []performedSong
	for _, set := range s.Sets.Set {
		for _, song := range set.Songs {
			if song.Tape || normalizeTitle(song.Name) == "" {
				continue
			}
			songs = append(songs, performedSong{Song: song, encore: set.Encore > 0})
		}
	}
	return songs
}

type songStats struct {
	song    setlist.Song
	plays   int
	encores int
	posSum  float64
}

func (s *songStats) position() float64 {
	return s.posSum / float64(s.plays)
}

// typicalSetlist combines shows, newest first, into one setlist of the songs
// played at half or more of them. Songs are ordered by where they usually
// come in the show, as a fraction of the way through, and songs that were
// mostly encores go in an encore set. It also returns how many shows played
// each song, in setlist order.
func typicalSetlist(shows []setlist.Setlist) (setlist.Setlist, []int) {
	stats := make(map[string]*songStats)
	var keys []string
	for _, show := range shows {
		songs := performedSongs(show)
		seen := make(map[string]bool)
		for i, song := range songs {
			key := normalizeTitle(song.Name)
			if seen[key] {
				// count a song played twice in one show once
				continue
			}
			seen[key] = true
			st, ok := stats[key]
			if !ok {
				// use the newest show's name for the song
				st = &songStats{song: song.Song}
				stats[key] = st
				keys = append(keys, key)
			}
			st.plays++
			if song.encore {
				st.encores++
			}
			pos := 0.5
			if len(songs) > 1 {
				pos = float64(i) / float64(len(songs)-1)
			}
			st.posSum += pos
		}
	}

	var main, encore []*songStats
	for _, key := range keys {
		st := stats[key]
		if st.plays*2 < len(shows) {
			continue
		}
		if st.encores*2 > st.plays {
			encore = append(encore, st)
		} else {
			main = append(main, st)
		}
	}
	byPosition := func(list []*songStats) {
		sort.SliceStable(list, func(i, j int) bool {
			return list[i].position() < list[j].position()
		})
	}
	byPosition(main)
	byPosition(encore)

	newest := shows[0]
	typical := setlist.Setlist{
		EventDate: newest.EventDate,
		Artist:    newest.Artist,
		Tour:      newest.Tour,
		Url:       newest.Artist.Url,
	}
	var plays []int
	addSet := func(list []*songStats, encoreNum int) {
		if len(list) == 0 {
			return
		}
		set := setlist.Set{Encore: encoreNum}
		for _, st := range list {
			song := st.song
			song.Info = ""
			set.Songs = append(set.Songs, song)
			plays = append(plays, st.plays)
		}
		typical.Sets.Set = append(typical.Sets.Set, set)
	}
	addSet(main, 0)
	addSet(encore, 1)
	return typical, plays
}
