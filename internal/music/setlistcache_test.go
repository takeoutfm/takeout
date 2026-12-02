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
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"takeoutfm.dev/takeout/lib/client"
	"takeoutfm.dev/takeout/lib/setlist"
	"takeoutfm.dev/takeout/model"
)

const ironMaidenARID = "ca891d65-d9b0-4258-89f7-e6ba29d83767"

// countingSetlistFM answers from the saved Iron Maiden 2022 results and
// counts requests.
type countingSetlistFM struct {
	t        *testing.T
	requests []string
	version  string // when set, replaces the versionId of every setlist
}

func (s *countingSetlistFM) RoundTrip(r *http.Request) (*http.Response, error) {
	s.requests = append(s.requests, r.URL.Path)
	var body []byte
	switch {
	case strings.HasSuffix(r.URL.Path, "/setlists"):
		data, err := os.ReadFile("../../lib/setlist/test/artist_" + ironMaidenARID + "_2022_1.json")
		if err != nil {
			s.t.Fatal(err)
		}
		if s.version != "" {
			var page setlist.SetlistPage
			json.Unmarshal(data, &page)
			for i := range page.Setlist {
				page.Setlist[i].VersionId = s.version
			}
			data, _ = json.Marshal(page)
		}
		body = data
	case strings.Contains(r.URL.Path, "/setlist/"):
		body = []byte(`{"id":"abc12345","versionId":"v1","eventDate":"01-01-2023"}`)
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(bytes.NewReader(body)),
		Header:     make(http.Header),
	}, nil
}

func makeSetlistMusic(t *testing.T) (*Music, *countingSetlistFM) {
	m := makeMusic(t)
	// the test database is shared by the package's tests
	m.db.Unscoped().Where("1 = 1").Delete(&model.Setlist{})
	fm := &countingSetlistFM{t: t}
	m.setlist = setlist.NewClient(setlist.Config{ApiKey: "test"},
		client.NewTransportGetter(client.Config{UserAgent: "test/1.0"}, fm))
	return m, fm
}

func cachedRow(m *Music, id string) (model.Setlist, bool) {
	var rows []model.Setlist
	m.db.Where("sl_id = ?", id).Find(&rows)
	if len(rows) == 0 {
		return model.Setlist{}, false
	}
	return rows[0], true
}

func TestSetlistFromPageNotFetchedAgain(t *testing.T) {
	m, fm := makeSetlistMusic(t)
	artist := model.Artist{Name: "Iron Maiden", ARID: ironMaidenARID}

	page, err := m.ArtistSetlists(artist, 1)
	if err != nil || len(page.Setlist) != 20 {
		t.Fatalf("page: %v %d", err, len(page.Setlist))
	}
	// opening a show from the page uses the saved copy
	s, err := m.Setlist("23be88f3")
	if err != nil {
		t.Fatal(err)
	}
	if s.Venue.Name != "Amalie Arena" || len(s.Songs()) != 19 {
		t.Errorf("unexpected setlist %s %d", s.Venue.Name, len(s.Songs()))
	}
	if len(fm.requests) != 1 {
		t.Errorf("expected 1 request, got %v", fm.requests)
	}
}

func TestSetlistFetchedOnceThenCached(t *testing.T) {
	m, fm := makeSetlistMusic(t)
	for range 3 {
		if _, err := m.Setlist("abc12345"); err != nil {
			t.Fatal(err)
		}
	}
	if len(fm.requests) != 1 {
		t.Errorf("expected 1 request, got %v", fm.requests)
	}
}

func TestSetlistCacheExpires(t *testing.T) {
	m, fm := makeSetlistMusic(t)
	m.Setlist("abc12345")

	// past the cache age it's fetched again
	old := time.Now().Add(-m.setlistCacheAge() - time.Minute)
	m.db.Model(&model.Setlist{}).Where("sl_id = ?", "abc12345").Update("fetched", old)
	m.Setlist("abc12345")
	if len(fm.requests) != 2 {
		t.Errorf("expected 2 requests, got %v", fm.requests)
	}
	row, ok := cachedRow(m, "abc12345")
	if !ok || time.Since(row.Fetched) > time.Minute {
		t.Errorf("expected a fresh row, got %+v", row)
	}
}

func TestSetlistCacheDeletesExpired(t *testing.T) {
	m, _ := makeSetlistMusic(t)
	m.Setlist("abc12345")
	old := time.Now().Add(-m.setlistCacheAge() - time.Minute)
	m.db.Model(&model.Setlist{}).Where("sl_id = ?", "abc12345").Update("fetched", old)

	// saving anything removes expired rows
	m.ArtistSetlists(model.Artist{ARID: ironMaidenARID}, 1)
	if _, ok := cachedRow(m, "abc12345"); ok {
		t.Error("expected expired row to be deleted")
	}
	var count int64
	m.db.Unscoped().Model(&model.Setlist{}).Where("sl_id = ?", "abc12345").Count(&count)
	if count != 0 {
		t.Error("expected expired row to be gone, not soft deleted")
	}
}

func TestSetlistCacheVersion(t *testing.T) {
	m, fm := makeSetlistMusic(t)
	artist := model.Artist{ARID: ironMaidenARID}
	m.ArtistSetlists(artist, 1)
	first, _ := cachedRow(m, "23be88f3")

	// the same version again keeps the fetch time, so it still expires on time
	time.Sleep(10 * time.Millisecond)
	m.ArtistSetlists(artist, 1)
	same, _ := cachedRow(m, "23be88f3")
	if !same.Fetched.Equal(first.Fetched) {
		t.Errorf("fetch time changed for the same version")
	}

	// an edited setlist replaces the saved one
	fm.version = "edited"
	m.ArtistSetlists(artist, 1)
	edited, _ := cachedRow(m, "23be88f3")
	if edited.VersionID != "edited" || !edited.Fetched.After(first.Fetched) || edited.ID != first.ID {
		t.Errorf("expected replaced row, got %+v", edited)
	}
}
