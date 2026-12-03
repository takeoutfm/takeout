// Copyright 2023 defsub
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

package setlist // import "takeoutfm.dev/takeout/lib/setlist"

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"takeoutfm.dev/takeout/lib/client"
)

//go:embed test/*.json
var jsonFiles embed.FS

const ironMaiden = "ca891d65-d9b0-4258-89f7-e6ba29d83767"

func jsonFile(name string) string {
	d, err := jsonFiles.ReadFile(name)
	if err != nil {
		return ""
	}
	return string(d)
}

// setlistById finds a setlist in the embedded search results.
func setlistById(id string) string {
	for page := 1; page <= 3; page++ {
		var result SetlistPage
		file := fmt.Sprintf("test/artist_%s_2022_%d.json", ironMaiden, page)
		json.Unmarshal([]byte(jsonFile(file)), &result)
		for _, s := range result.Setlist {
			if s.Id == id {
				d, _ := json.Marshal(s)
				return string(d)
			}
		}
	}
	return ""
}

type setlistServer struct {
	t        *testing.T
	requests []string
}

func (s *setlistServer) RoundTrip(r *http.Request) (*http.Response, error) {
	s.t.Logf("got %s\n", r.URL.String())
	s.requests = append(s.requests, r.URL.String())
	if r.Header.Get("x-api-key") == "" {
		s.t.Errorf("missing api key")
	}

	var body string
	q := r.URL.Query()
	page := q.Get("p")
	switch {
	case r.URL.Path == "/rest/1.0/search/setlists":
		if q.Get("artistMbid") == ironMaiden && q.Get("year") == "2022" {
			body = jsonFile(fmt.Sprintf("test/artist_%s_2022_%s.json", ironMaiden, page))
		}
	case r.URL.Path == "/rest/1.0/artist/"+ironMaiden+"/setlists":
		// reuse the 2022 search results as the newest pages
		body = jsonFile(fmt.Sprintf("test/artist_%s_2022_%s.json", ironMaiden, page))
	case strings.HasPrefix(r.URL.Path, "/rest/1.0/setlist/"):
		body = setlistById(strings.TrimPrefix(r.URL.Path, "/rest/1.0/setlist/"))
	}

	status := http.StatusOK
	if body == "" {
		status = http.StatusNotFound
		body = `{"code":404,"status":"Not Found","message":"not found"}`
	}
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(bytes.NewBufferString(body)),
		Header:     make(http.Header),
	}, nil
}

func makeClient(t *testing.T) (*Client, *setlistServer) {
	server := &setlistServer{t: t}
	c := client.NewTransportGetter(client.Config{UserAgent: "test/1.0"}, server)
	return NewClient(Config{ApiKey: "test"}, c), server
}

func TestArtistYear(t *testing.T) {
	s, _ := makeClient(t)
	result, err := s.ArtistYear(ironMaiden, 2022, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 57 {
		t.Fatalf("expected 57 setlists, got %d", len(result))
	}
	for _, sl := range result {
		t.Logf("%s %s @ %s, %s, %s\n", sl.Tour.Name, sl.EventTime().Format("Mon, Jan 2, 2006"),
			sl.Venue.Name, sl.Venue.City.Name, sl.Venue.City.Country.Name)
	}
}

func TestSearchAllMaxPages(t *testing.T) {
	s, server := makeClient(t)
	result, err := s.SearchAll(Query{ArtistMbid: ironMaiden, Year: 2022}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 40 {
		t.Fatalf("expected 40 setlists, got %d", len(result))
	}
	if len(server.requests) != 2 {
		t.Fatalf("expected 2 requests, got %d", len(server.requests))
	}
}

func TestArtistSetlists(t *testing.T) {
	s, _ := makeClient(t)
	page, err := s.ArtistSetlists(ironMaiden, 1)
	if err != nil {
		t.Fatal(err)
	}
	if page.Page != 1 || page.Pages() != 3 || len(page.Setlist) != 20 {
		t.Fatalf("unexpected page %d of %d with %d setlists",
			page.Page, page.Pages(), len(page.Setlist))
	}
}

func TestSetlist(t *testing.T) {
	s, _ := makeClient(t)
	sl, err := s.Setlist("23be88f3")
	if err != nil {
		t.Fatal(err)
	}
	if sl.Venue.Name != "Amalie Arena" {
		t.Errorf("unexpected venue %q", sl.Venue.Name)
	}
	if !sl.EventTime().Equal(time.Date(2022, 10, 27, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("unexpected date %s", sl.EventTime())
	}

	songs := sl.Songs()
	if len(songs) != 19 {
		t.Fatalf("expected 19 songs, got %d", len(songs))
	}
	if !songs[0].Tape || songs[0].Name != "Transylvania" {
		t.Errorf("expected tape intro, got %+v", songs[0])
	}
	if songs[1].Cover == nil || songs[1].Cover.Name != "UFO" {
		t.Errorf("expected UFO cover, got %+v", songs[1])
	}
	if songs[2].Name != "Senjutsu" || songs[2].Tape || songs[2].Cover != nil {
		t.Errorf("unexpected song %+v", songs[2])
	}
	last := sl.Sets.Set[len(sl.Sets.Set)-1]
	if last.Encore != 2 {
		t.Errorf("expected encore 2, got %d", last.Encore)
	}
}

func TestSetlistNotFound(t *testing.T) {
	s, _ := makeClient(t)
	_, err := s.Setlist("0000beef")
	var statusErr *client.StatusError
	if !errors.As(err, &statusErr) || statusErr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 error, got %v", err)
	}
}

func TestSearchNoResults(t *testing.T) {
	s, _ := makeClient(t)
	page, err := s.Search(Query{ArtistMbid: ironMaiden, CityName: "Nowhere",
		Date: time.Date(2022, 1, 2, 0, 0, 0, 0, time.UTC)}, 1)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if len(page.Setlist) != 0 || page.Pages() != 0 {
		t.Fatalf("expected empty page, got %+v", page)
	}
}

func TestQueryValues(t *testing.T) {
	q := Query{ArtistMbid: ironMaiden, CityName: "São Paulo", VenueName: "A & B",
		Date: time.Date(2022, 9, 4, 0, 0, 0, 0, time.UTC)}
	v := q.values()
	if v.Get("date") != "04-09-2022" {
		t.Errorf("unexpected date %q", v.Get("date"))
	}
	if v.Has("year") || v.Has("tourName") {
		t.Errorf("empty fields should not be sent: %s", v.Encode())
	}
	if !strings.Contains(v.Encode(), "venueName=A+%26+B") {
		t.Errorf("venue not escaped: %s", v.Encode())
	}
}

// failServer fails the test when a request is made.
type failServer struct{ t *testing.T }

func (f *failServer) RoundTrip(r *http.Request) (*http.Response, error) {
	f.t.Errorf("unexpected request %s", r.URL)
	return nil, errors.New("unexpected request")
}

func TestInvalidIDs(t *testing.T) {
	c := client.NewTransportGetter(client.Config{UserAgent: "test/1.0"}, &failServer{t: t})
	s := NewClient(Config{ApiKey: "key"}, c)
	for _, id := range []string{"", ".", "..", "../artist/x", "a/b", "a?p=1",
		"23BE88F3", "23be88f3 ", "a\r\nX: y", "doesnotexist", strings.Repeat("a", 17)} {
		if _, err := s.Setlist(id); !errors.Is(err, ErrInvalidID) {
			t.Errorf("%q: expected ErrInvalidID, got %v", id, err)
		}
	}
	for _, mbid := range []string{"", "..", "../search/setlists", ironMaiden + "/x", "x" + ironMaiden} {
		if _, err := s.ArtistSetlists(mbid, 1); !errors.Is(err, ErrInvalidID) {
			t.Errorf("%q: expected ErrInvalidID, got %v", mbid, err)
		}
		if mbid == "" {
			continue // an empty mbid searches without an artist
		}
		if _, err := s.Search(Query{ArtistMbid: mbid}, 1); !errors.Is(err, ErrInvalidID) {
			t.Errorf("%q: expected ErrInvalidID from search, got %v", mbid, err)
		}
	}
	if !ValidID("23be88f3") || !ValidID("63de4613") || !ValidMBID(ironMaiden) {
		t.Error("expected valid ids")
	}
}

func TestNoApiKey(t *testing.T) {
	c := client.NewTransportGetter(client.Config{UserAgent: "test/1.0"}, &setlistServer{t: t})
	s := NewClient(Config{}, c)
	if s.Enabled() {
		t.Fatal("expected disabled")
	}
	if _, err := s.ArtistSetlists(ironMaiden, 1); !errors.Is(err, ErrNoApiKey) {
		t.Fatalf("expected ErrNoApiKey, got %v", err)
	}
}

func TestHost(t *testing.T) {
	for base, want := range map[string]string{
		"":                       "api.setlist.fm",
		"http://localhost:8089/": "localhost",
	} {
		s := NewClient(Config{BaseURL: base}, nil)
		if got := s.Host(); got != want {
			t.Errorf("%q: got %q, want %q", base, got, want)
		}
	}
}
