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

// Command setlistfm is a fake setlist.fm API for development. It serves the
// setlists in saved search results, such as lib/setlist/test/*.json, so the
// server can be tried without an API key:
//
//	go run ./tools/cmd/setlistfm -addr localhost:8089
//
// and in the server config:
//
//	Setlist:
//	  ApiKey: anything
//	  BaseURL: http://localhost:8089/rest/1.0
//
// It answers the artist setlists, setlist search and setlist endpoints, 20
// per page, newest first, with 404 when nothing matches as setlist.fm does.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"takeoutfm.dev/takeout/lib/setlist"
)

const (
	prefix       = "/rest/1.0"
	itemsPerPage = 20
)

type server struct {
	setlists  []setlist.Setlist // newest first
	anyArtist bool
}

func main() {
	addr := flag.String("addr", "localhost:8089", "listen address")
	dir := flag.String("dir", "lib/setlist/test", "directory of saved setlist.fm search results (*.json)")
	anyArtist := flag.Bool("any-artist", false, "answer every artist with all setlists")
	upcoming := flag.Bool("upcoming", false, "add an upcoming show with no songs, as setlist.fm lists future shows")
	flag.Parse()

	setlists, err := load(*dir)
	if err != nil {
		log.Fatal(err)
	}
	if len(setlists) == 0 {
		log.Fatalf("no setlists in %s", *dir)
	}
	if *upcoming {
		next := setlists[0]
		next.Id = "upcoming"
		next.VersionId = ""
		next.EventDate = time.Now().AddDate(0, 0, 7).Format("02-01-2006")
		next.Sets = setlist.Sets{}
		next.Info = ""
		setlists = append([]setlist.Setlist{next}, setlists...)
	}
	log.Printf("serving %d setlists from %s on http://%s%s\n", len(setlists), *dir, *addr, prefix)

	s := &server{setlists: setlists, anyArtist: *anyArtist}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+prefix+"/artist/{mbid}/setlists", s.artistSetlists)
	mux.HandleFunc("GET "+prefix+"/search/setlists", s.search)
	mux.HandleFunc("GET "+prefix+"/setlist/{id}", s.setlist)
	log.Fatal(http.ListenAndServe(*addr, s.checkKey(mux)))
}

// load reads every setlist in the saved result pages, without duplicates,
// newest first.
func load(dir string) ([]setlist.Setlist, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	var list []setlist.Setlist
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		var page setlist.SetlistPage
		if err := json.Unmarshal(data, &page); err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
		for _, s := range page.Setlist {
			if !seen[s.Id] {
				seen[s.Id] = true
				list = append(list, s)
			}
		}
	}
	slices.SortStableFunc(list, func(a, b setlist.Setlist) int {
		return b.EventTime().Compare(a.EventTime())
	})
	return list, nil
}

func (s *server) checkKey(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log.Printf("%s %s\n", r.Method, r.URL)
		if r.Header.Get("x-api-key") == "" {
			writeError(w, http.StatusForbidden, "Forbidden")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *server) artistSetlists(w http.ResponseWriter, r *http.Request) {
	mbid := r.PathValue("mbid")
	s.writePage(w, r, s.filter(func(sl setlist.Setlist) bool {
		return s.anyArtist || sl.Artist.Mbid == mbid
	}))
}

func (s *server) search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	match := func(want, got string) bool {
		return want == "" || strings.EqualFold(want, got)
	}
	contains := func(want, got string) bool {
		return want == "" || strings.Contains(strings.ToLower(got), strings.ToLower(want))
	}
	s.writePage(w, r, s.filter(func(sl setlist.Setlist) bool {
		mbid := q.Get("artistMbid")
		year := q.Get("year")
		return (s.anyArtist || match(mbid, sl.Artist.Mbid)) &&
			match(q.Get("date"), sl.EventDate) &&
			(year == "" || strconv.Itoa(sl.EventTime().Year()) == year) &&
			match(q.Get("cityName"), sl.Venue.City.Name) &&
			match(q.Get("stateCode"), sl.Venue.City.StateCode) &&
			match(q.Get("countryCode"), sl.Venue.City.Country.Code) &&
			contains(q.Get("venueName"), sl.Venue.Name) &&
			contains(q.Get("tourName"), sl.Tour.Name)
	}))
}

func (s *server) setlist(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	for _, sl := range s.setlists {
		if sl.Id == id {
			writeJson(w, sl)
			return
		}
	}
	writeError(w, http.StatusNotFound, "Not Found")
}

func (s *server) filter(keep func(setlist.Setlist) bool) []setlist.Setlist {
	var list []setlist.Setlist
	for _, sl := range s.setlists {
		if keep(sl) {
			list = append(list, sl)
		}
	}
	return list
}

func (s *server) writePage(w http.ResponseWriter, r *http.Request, list []setlist.Setlist) {
	page, err := strconv.Atoi(r.URL.Query().Get("p"))
	if err != nil || page < 1 {
		page = 1
	}
	start := (page - 1) * itemsPerPage
	if start >= len(list) {
		writeError(w, http.StatusNotFound, "Not Found")
		return
	}
	end := min(start+itemsPerPage, len(list))
	writeJson(w, setlist.SetlistPage{
		Type:         "setlists",
		ItemsPerPage: itemsPerPage,
		Page:         page,
		Total:        len(list),
		Setlist:      list[start:end],
	})
}

func writeJson(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, status string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]any{"code": code, "status": status, "message": status})
}
