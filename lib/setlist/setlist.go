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

// Package setlist is a client for the setlist.fm REST API.
//
// See https://api.setlist.fm/docs/1.0/index.html. Requests are rate limited
// by the client.Getter and the API returns 20 setlists per page.
package setlist // import "takeoutfm.dev/takeout/lib/setlist"

import (
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"takeoutfm.dev/takeout/lib/client"
)

const (
	// DefaultBaseURL is used when Config.BaseURL is empty.
	DefaultBaseURL = "https://api.setlist.fm/rest/1.0"
	dateFormat     = "02-01-2006"
)

var (
	ErrNoApiKey  = errors.New("setlist.fm api key not configured")
	ErrInvalidID = errors.New("invalid setlist.fm id")

	// setlist ids are hex, like 23be88f3
	idRegexp = regexp.MustCompile(`^[0-9a-f]{4,16}$`)
	// MusicBrainz ids are UUIDs
	mbidRegexp = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
)

// ValidID is true for a well-formed setlist id. Anything else is never sent
// to setlist.fm.
func ValidID(id string) bool {
	return idRegexp.MatchString(id)
}

// ValidMBID is true for a well-formed MusicBrainz id.
func ValidMBID(mbid string) bool {
	return mbidRegexp.MatchString(mbid)
}

type Config struct {
	ApiKey string
	// BaseURL overrides the API location, such as for a local test server.
	BaseURL string
}

type Client struct {
	config Config
	client client.Getter
}

func NewClient(config Config, client client.Getter) *Client {
	return &Client{
		config: config,
		client: client,
	}
}

func (s *Client) baseURL() string {
	if s.config.BaseURL != "" {
		return strings.TrimSuffix(s.config.BaseURL, "/")
	}
	return DefaultBaseURL
}

// Host is the API's host name, as the client.RateLimiter knows it.
func (s *Client) Host() string {
	u, err := url.Parse(s.baseURL())
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// Enabled is true when an API key is configured.
func (s *Client) Enabled() bool {
	return s.config.ApiKey != ""
}

type Artist struct {
	Mbid           string `json:"mbid"`
	Tmid           int    `json:"tmid"`
	Name           string `json:"name"`
	SortName       string `json:"sortName"`
	Disambiguation string `json:"disambiguation"`
	Url            string `json:"url"`
}

type Country struct {
	Name string `json:"name"`
	Code string `json:"code"`
}

type City struct {
	Id        string  `json:"id"`
	Name      string  `json:"name"`
	State     string  `json:"state"`
	StateCode string  `json:"stateCode"`
	Country   Country `json:"country"`
}

type Venue struct {
	Id   string `json:"id"`
	Name string `json:"name"`
	Url  string `json:"url"`
	City City   `json:"city"`
}

type Tour struct {
	Name string `json:"name"`
}

type Song struct {
	Name string `json:"name"`
	Info string `json:"info"`
	// Tape is true for recorded music played at the show, such as an intro.
	Tape bool `json:"tape"`
	// Cover is the original artist when the song is a cover.
	Cover *Artist `json:"cover"`
	// With is a guest artist who played on the song.
	With *Artist `json:"with"`
}

type Set struct {
	// Encore is 0 for a main set, otherwise the encore number.
	Encore int    `json:"encore"`
	Name   string `json:"name"`
	Songs  []Song `json:"song"`
}

type Sets struct {
	Set []Set `json:"set"`
}

type Setlist struct {
	Id          string `json:"id"`
	VersionId   string `json:"versionId"`
	EventDate   string `json:"eventDate"`
	LastUpdated string `json:"lastUpdated"`
	Artist      Artist `json:"artist"`
	Venue       Venue  `json:"venue"`
	Tour        Tour   `json:"tour"`
	Sets        Sets   `json:"sets"`
	Info        string `json:"info"`
	Url         string `json:"url"`
}

func (s Setlist) EventTime() time.Time {
	t, err := time.Parse(dateFormat, s.EventDate)
	if err != nil {
		return time.Time{}
	}
	return t
}

// Songs returns every song in the order played, main sets then encores.
func (s Setlist) Songs() []Song {
	var songs []Song
	for _, set := range s.Sets.Set {
		songs = append(songs, set.Songs...)
	}
	return songs
}

type SetlistPage struct {
	Type         string    `json:"type"`
	ItemsPerPage int       `json:"itemsPerPage"`
	Page         int       `json:"page"`
	Total        int       `json:"total"`
	Setlist      []Setlist `json:"setlist"`
}

// Pages is the total number of pages available.
func (p SetlistPage) Pages() int {
	if p.ItemsPerPage == 0 {
		return 0
	}
	return (p.Total + p.ItemsPerPage - 1) / p.ItemsPerPage
}

// Query holds search parameters for setlists. Empty fields are not sent.
type Query struct {
	ArtistMbid  string
	Date        time.Time
	Year        int
	CityName    string
	StateCode   string
	CountryCode string
	VenueName   string
	TourName    string
}

func (q Query) values() url.Values {
	v := url.Values{}
	if q.ArtistMbid != "" {
		v.Set("artistMbid", q.ArtistMbid)
	}
	if !q.Date.IsZero() {
		v.Set("date", q.Date.Format(dateFormat))
	}
	if q.Year != 0 {
		v.Set("year", strconv.Itoa(q.Year))
	}
	if q.CityName != "" {
		v.Set("cityName", q.CityName)
	}
	if q.StateCode != "" {
		v.Set("stateCode", q.StateCode)
	}
	if q.CountryCode != "" {
		v.Set("countryCode", q.CountryCode)
	}
	if q.VenueName != "" {
		v.Set("venueName", q.VenueName)
	}
	if q.TourName != "" {
		v.Set("tourName", q.TourName)
	}
	return v
}

// ArtistSetlists returns one page of an artist's setlists, newest first.
// Pages start at 1.
func (s *Client) ArtistSetlists(mbid string, page int) (SetlistPage, error) {
	if !ValidMBID(mbid) {
		return SetlistPage{}, ErrInvalidID
	}
	v := url.Values{}
	v.Set("p", strconv.Itoa(max(page, 1)))
	return s.fetchPage(s.baseURL() + "/artist/" + url.PathEscape(mbid) + "/setlists?" + v.Encode())
}

// Search returns one page of setlists matching the query. Pages start at 1.
// No matches is an empty page, not an error.
func (s *Client) Search(q Query, page int) (SetlistPage, error) {
	if q.ArtistMbid != "" && !ValidMBID(q.ArtistMbid) {
		return SetlistPage{}, ErrInvalidID
	}
	v := q.values()
	v.Set("p", strconv.Itoa(max(page, 1)))
	return s.fetchPage(s.baseURL() + "/search/setlists?" + v.Encode())
}

// SearchAll returns setlists matching the query from up to maxPages pages.
func (s *Client) SearchAll(q Query, maxPages int) ([]Setlist, error) {
	var list []Setlist
	for page := 1; page <= maxPages; page++ {
		result, err := s.Search(q, page)
		if err != nil {
			return list, err
		}
		list = append(list, result.Setlist...)
		if len(result.Setlist) == 0 || page >= result.Pages() {
			break
		}
	}
	return list, nil
}

// ArtistYear returns an artist's setlists for a year, up to maxPages pages.
func (s *Client) ArtistYear(mbid string, year int, maxPages int) ([]Setlist, error) {
	return s.SearchAll(Query{ArtistMbid: mbid, Year: year}, maxPages)
}

// Setlist returns the current version of a setlist by its id.
func (s *Client) Setlist(id string) (Setlist, error) {
	if !ValidID(id) {
		return Setlist{}, ErrInvalidID
	}
	var result Setlist
	err := s.get(s.baseURL()+"/setlist/"+url.PathEscape(id), &result)
	return result, err
}

func (s *Client) fetchPage(url string) (SetlistPage, error) {
	var result SetlistPage
	err := s.get(url, &result)
	if isNotFound(err) {
		// setlist.fm responds 404 when a search has no results
		return SetlistPage{}, nil
	}
	return result, err
}

func (s *Client) get(url string, result any) error {
	if !s.Enabled() {
		return ErrNoApiKey
	}
	headers := map[string]string{
		"Accept":    "application/json",
		"x-api-key": s.config.ApiKey,
	}
	return s.client.GetJsonWith(headers, url, result)
}

func isNotFound(err error) bool {
	var statusErr *client.StatusError
	return errors.As(err, &statusErr) && statusErr.Code == http.StatusNotFound
}
