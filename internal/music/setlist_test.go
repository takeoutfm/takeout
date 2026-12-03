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
	"fmt"
	"testing"

	"takeoutfm.dev/takeout/lib/setlist"
	"takeoutfm.dev/takeout/model"
)

func TestNormalizeTitle(t *testing.T) {
	tests := []struct{ in, out string }{
		{"Don't Stop Me Now!", "dont stop me now"},
		{"Rock & Roll", "rock and roll"},
		{"  2 Minutes to Midnight ", "2 minutes to midnight"},
		{"Hallowed Be Thy Name…", "hallowed be thy name"},
		{"Motörhead", "motorhead"},
		{"Electric Café", "electric cafe"},
		{"Electric Cafe", "electric cafe"},
		{"Ithica 27 ϕ 9", "ithica 27 φ 9"},
		{"Ithica 27 ɸ 9", "ithica 27 φ 9"},
		{"Ithica 27 Φ 9", "ithica 27 φ 9"},
		{"Straße", "strasse"},
		{"Smørrebrød", "smorrebrod"},
		{"Ｆｕｌｌ ﬁve", "full five"},
		{"Señor", "senor"},
		{"!!!", ""},
	}
	for _, tc := range tests {
		if got := normalizeTitle(tc.in); got != tc.out {
			t.Errorf("normalizeTitle(%q) = %q, want %q", tc.in, got, tc.out)
		}
	}
}

func TestBaseTitle(t *testing.T) {
	tests := []struct{ in, out string }{
		{"Run to the Hills - 2015 Remaster", "Run to the Hills"},
		{"Aces High (Live) [Remastered]", "Aces High  "},
		{"- Intro", "- Intro"},
	}
	for _, tc := range tests {
		if got := baseTitle(tc.in); got != tc.out {
			t.Errorf("baseTitle(%q) = %q, want %q", tc.in, got, tc.out)
		}
	}
}

func TestPreferTrack(t *testing.T) {
	a := model.Track{Date: "1982"}
	b := model.Track{Date: "1985"}
	if !preferTrack(a, b) || preferTrack(b, a) {
		t.Error("expect earliest date")
	}
	if !preferTrack(b, model.Track{}) {
		t.Error("expect a date over no date")
	}
}

func addTracks(t *testing.T, m *Music, artist string, tracks ...model.Track) {
	for i, tr := range tracks {
		tr.Artist = artist
		tr.Key = fmt.Sprintf("%s/%d/%s", artist, i, tr.Title)
		if err := m.createTrack(&tr); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSetlistTracks(t *testing.T) {
	m := makeMusic(t)

	band := model.Artist{Name: "setlist band", ARID: "11111111-1111-1111-1111-111111111111"}
	original := model.Artist{Name: "setlist original", ARID: "22222222-2222-2222-2222-222222222222"}
	for _, a := range []*model.Artist{&band, &original} {
		if err := m.createArtist(a); err != nil {
			t.Fatal(err)
		}
	}
	addTracks(t, m, band.Name,
		model.Track{Title: "Aces High (Live)", Date: "1985", Release: "Live After Death"},
		model.Track{Title: "Aces High", Date: "1984", Release: "Powerslave"},
		model.Track{Title: "Run to the Hills - 2015 Remaster", Date: "2015", Release: "Remasters"},
		model.Track{Title: "Wasted Years", Date: "1986", Release: "Somewhere in Time"},
		model.Track{Title: "Stranger in a Strange Land", Date: "1986", Release: "Somewhere in Time"},
		model.Track{Title: "Transylvania", Date: "1980", Release: "Iron Maiden"},
	)
	addTracks(t, m, original.Name,
		model.Track{Title: "Doctor Doctor", Date: "1974", Release: "Phenomenon"},
	)

	cover := &setlist.Artist{Mbid: original.ARID, Name: "Original (setlist.fm name)"}
	s := setlist.Setlist{
		Id:     "test",
		Artist: setlist.Artist{Mbid: band.ARID, Name: band.Name},
		Sets: setlist.Sets{Set: []setlist.Set{
			{Songs: []setlist.Song{
				{Name: "Doctor Doctor", Tape: true, Cover: cover},
				{Name: "Transylvania", Tape: true},
				{Name: "Aces High"},
				{Name: "Run to the Hills"},
				{Name: "Wasted Years / Stranger in a Strange Land / Not In Library"},
				{Name: "Not In Library"},
				{Name: ""},
			}},
			{Encore: 1, Songs: []setlist.Song{
				{Name: "aces high!", Info: "again"},
			}},
		}},
	}

	result := m.SetlistTracks(s)
	if len(result.Songs) != 8 {
		t.Fatalf("expected 8 songs, got %d", len(result.Songs))
	}

	expect := []struct {
		releases []string
		cover    string
		encore   int
	}{
		{[]string{"Phenomenon"}, "Original (setlist.fm name)", 0},
		{[]string{"Iron Maiden"}, "", 0},
		{[]string{"Powerslave"}, "", 0},
		{[]string{"Remasters"}, "", 0},
		{[]string{"Somewhere in Time", "Somewhere in Time"}, "", 0},
		{nil, "", 0},
		{nil, "", 0},
		{[]string{"Powerslave"}, "", 1},
	}
	for i, e := range expect {
		song := result.Songs[i]
		var releases []string
		for _, tr := range song.Tracks {
			releases = append(releases, tr.Release)
		}
		if fmt.Sprint(releases) != fmt.Sprint(e.releases) {
			t.Errorf("song %d %q: got releases %v, want %v", i, song.Name, releases, e.releases)
		}
		if song.Cover != e.cover || song.Encore != e.encore {
			t.Errorf("song %d %q: got cover %q encore %d", i, song.Name, song.Cover, song.Encore)
		}
	}

	// 6 performed songs, 4 of them in the library
	if result.Total() != 6 || result.Matched() != 4 {
		t.Errorf("expected 4 of 6 matched, got %d of %d", result.Matched(), result.Total())
	}
	if n := len(result.Tracks(false)); n != 5 {
		t.Errorf("expected 5 tracks without tape, got %d", n)
	}
	if n := len(result.Tracks(true)); n != 7 {
		t.Errorf("expected 7 tracks with tape, got %d", n)
	}
}

func TestSetlistArtistNotInLibrary(t *testing.T) {
	m := makeMusic(t)
	s := setlist.Setlist{
		Artist: setlist.Artist{Mbid: "33333333-3333-3333-3333-333333333333", Name: "nobody"},
		Sets:   setlist.Sets{Set: []setlist.Set{{Songs: []setlist.Song{{Name: "Aces High"}}}}},
	}
	result := m.SetlistTracks(s)
	if result.Matched() != 0 || result.Total() != 1 {
		t.Errorf("expected 0 of 1 matched, got %d of %d", result.Matched(), result.Total())
	}
}

func TestArtistSetlistsNoMBID(t *testing.T) {
	m := makeMusic(t)
	_, err := m.ArtistSetlists(model.Artist{Name: "no mbid"}, 1)
	if !errors.Is(err, ErrArtistNoMBID) {
		t.Errorf("expected ErrArtistNoMBID, got %v", err)
	}
}
