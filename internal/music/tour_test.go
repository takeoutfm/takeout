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
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"takeoutfm.dev/takeout/lib/setlist"
	"takeoutfm.dev/takeout/model"
)

func show(sets ...[]string) setlist.Setlist {
	var s setlist.Setlist
	s.Tour.Name = "test tour"
	for i, names := range sets {
		set := setlist.Set{Encore: i}
		for _, name := range names {
			song := setlist.Song{Name: name}
			if strings.HasPrefix(name, "tape:") {
				song = setlist.Song{Name: strings.TrimPrefix(name, "tape:"), Tape: true}
			}
			set.Songs = append(set.Songs, song)
		}
		s.Sets.Set = append(s.Sets.Set, set)
	}
	return s
}

func setNames(s setlist.Setlist) []string {
	var out []string
	for _, set := range s.Sets.Set {
		var names []string
		for _, song := range set.Songs {
			names = append(names, song.Name)
		}
		out = append(out, fmt.Sprintf("%d:%s", set.Encore, strings.Join(names, ",")))
	}
	return out
}

func TestTypicalSetlist(t *testing.T) {
	shows := []setlist.Setlist{
		show([]string{"tape:Intro", "A", "B", "C", "D"}, []string{"E"}),
		show([]string{"tape:Intro", "A", "C", "B", "Rare", "D"}, []string{"E", "A"}),
		show([]string{"A", "B", "D", "c!"}, []string{"E"}),
		show([]string{"B", "A", "C", "D", "E"}),
	}
	typical, plays := typicalSetlist(shows)

	got := fmt.Sprint(setNames(typical))
	want := fmt.Sprint([]string{"0:A,B,C,D", "1:E"})
	if got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	// A is counted once in the show that played it twice; Rare is in 1 of 4
	if fmt.Sprint(plays) != fmt.Sprint([]int{4, 4, 4, 4, 4}) {
		t.Errorf("unexpected plays %v", plays)
	}
	if typical.Tour.Name != "test tour" {
		t.Errorf("unexpected tour %q", typical.Tour.Name)
	}
}

func TestTypicalSetlistFixture(t *testing.T) {
	data, err := os.ReadFile("../../lib/setlist/test/artist_ca891d65-d9b0-4258-89f7-e6ba29d83767_2022_1.json")
	if err != nil {
		t.Fatal(err)
	}
	var page setlist.SetlistPage
	if err := json.Unmarshal(data, &page); err != nil {
		t.Fatal(err)
	}
	typical, plays := typicalSetlist(page.Setlist)
	for i, s := range setNames(typical) {
		t.Logf("%d %s", i, s)
	}
	t.Logf("plays %v", plays)

	if len(typical.Sets.Set) != 2 {
		t.Fatalf("expected main set and encore, got %v", setNames(typical))
	}
	main, encore := typical.Sets.Set[0].Songs, typical.Sets.Set[1].Songs
	if main[0].Name != "Senjutsu" || main[len(main)-1].Name != "Iron Maiden" {
		t.Errorf("unexpected main set %v", setNames(typical))
	}
	if encore[len(encore)-1].Name != "Aces High" {
		t.Errorf("unexpected encore %v", setNames(typical))
	}
	for _, set := range typical.Sets.Set {
		for _, song := range set.Songs {
			if song.Tape {
				t.Errorf("unexpected tape %q", song.Name)
			}
		}
	}
}

func TestTourSetlistNoMBID(t *testing.T) {
	m := makeMusic(t)
	_, err := m.TourSetlist(model.Artist{Name: "no mbid"})
	if !errors.Is(err, ErrArtistNoMBID) {
		t.Errorf("expected ErrArtistNoMBID, got %v", err)
	}
}
