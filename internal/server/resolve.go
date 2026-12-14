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

package server

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"takeoutfm.dev/takeout/internal/config"
	"takeoutfm.dev/takeout/internal/music"
	"takeoutfm.dev/takeout/internal/radio"
	"takeoutfm.dev/takeout/lib/date"
	"takeoutfm.dev/takeout/lib/log"
	"takeoutfm.dev/takeout/lib/pls"
	"takeoutfm.dev/takeout/lib/str"
	"takeoutfm.dev/takeout/model"
	"takeoutfm.dev/takeout/spiff"
	"takeoutfm.dev/takeout/view"
)

func trackEntry(ctx Context, t model.Track) spiff.Entry {
	return spiff.Entry{
		Creator:    t.PreferredArtist(),
		Album:      t.ReleaseTitle,
		Title:      t.Title,
		Image:      ctx.TrackImage(t),
		Background: ctx.TrackBackground(t),
		Location:   []string{ctx.LocateTrack(t)},
		Identifier: []string{t.ETag},
		Size:       []int64{t.Size},
		Date:       date.FormatJson(t.ReleaseDate),
	}
}

func movieEntry(ctx Context, m model.Movie) spiff.Entry {
	return spiff.Entry{
		Creator:    "Movie", // TODO need better creator
		Album:      m.Title,
		Title:      m.Title,
		Image:      ctx.MovieImage(m),
		Background: ctx.MovieBackground(m),
		Location:   []string{ctx.LocateMovie(m)},
		Identifier: []string{m.ETag},
		Size:       []int64{m.Size},
		Date:       date.FormatJson(m.Date),
	}
}

func tvEpisodeEntry(ctx Context, series model.TVSeries, e model.TVEpisode) spiff.Entry {
	return spiff.Entry{
		Creator:    "TV", // TODO need better creator
		Album:      series.Name,
		Title:      e.Name,
		Image:      ctx.TVEpisodeImage(e),
		Background: ctx.TVEpisodeBackground(e),
		Location:   []string{ctx.LocateTVEpisode(e)},
		Identifier: []string{e.ETag},
		Size:       []int64{e.Size},
		Date:       date.FormatJson(e.Date),
	}
}

func episodeEntry(ctx Context, series model.Series, e model.Episode) spiff.Entry {
	author := e.Author
	if author == "" {
		author = series.Author
	}
	return spiff.Entry{
		Creator:    author,
		Album:      series.Title,
		Title:      e.Title,
		Image:      ctx.EpisodeImage(e),
		Background: ctx.EpisodeBackground(e),
		Location:   []string{ctx.LocateEpisode(e)},
		Identifier: []string{e.EID},
		Size:       []int64{e.Size},
		Date:       date.FormatJson(e.Date),
	}
}

func addTrackEntries(ctx Context, tracks []model.Track, entries []spiff.Entry) []spiff.Entry {
	for _, t := range tracks {
		entries = append(entries, trackEntry(ctx, t))
	}
	return entries
}

// albumCover is a compilation album's own cover (music.CoverSmall of its release, when that
// release has front or other artwork), or "" when it has none and the compilation's stands in. Never music.TrackCover: that caches
// by the track's REID, which is the compilation's.
func albumCover(a view.CompilationAlbum) string {
	r := a.Release
	if r.Artwork && (r.FrontArtwork || r.OtherArtwork != "") {
		return music.CoverSmall(r)
	}
	return ""
}

// albumImages maps a compilation's discs to their album's cover. Nil (every track its own
// release's cover) for anything that isn't a compilation with albums.
func albumImages(albums []view.CompilationAlbum) map[int]string {
	var images map[int]string
	for _, a := range albums {
		cover := albumCover(a)
		if cover == "" {
			continue
		}
		if images == nil {
			images = make(map[int]string)
		}
		for d := a.Disc; d < a.Disc+a.DiscCount; d++ {
			images[d] = cover
		}
	}
	return images
}

// addCompilationTrackEntries is addTrackEntries for a compilation's tracks, where a track on
// an album's disc shows that album's cover instead of the compilation's. A disc outside every
// album, or an album with no artwork of its own, keeps the compilation's cover.
func addCompilationTrackEntries(ctx Context, albums []view.CompilationAlbum, tracks []model.Track,
	entries []spiff.Entry) []spiff.Entry {
	images := albumImages(albums)
	for _, t := range tracks {
		e := trackEntry(ctx, t)
		if image, ok := images[t.DiscNum]; ok {
			e.Image = image
		}
		entries = append(entries, e)
	}
	return entries
}

func addMovieEntries(ctx Context, movies []model.Movie, entries []spiff.Entry) []spiff.Entry {
	for _, m := range movies {
		entries = append(entries, movieEntry(ctx, m))
	}
	return entries
}

func addTVEpisodeEntries(ctx Context, series model.TVSeries, episodes []model.TVEpisode,
	entries []spiff.Entry) []spiff.Entry {
	for _, e := range episodes {
		entries = append(entries, tvEpisodeEntry(ctx, series, e))
	}
	return entries
}

func addEpisodeEntries(ctx Context, series model.Series, episodes []model.Episode,
	entries []spiff.Entry) []spiff.Entry {
	for _, e := range episodes {
		entries = append(entries, episodeEntry(ctx, series, e))
	}
	return entries
}

func addStationEntries(ctx Context, station model.Station, entries []spiff.Entry) []spiff.Entry {
	plist := RefreshStation(ctx, &station)
	entries = append(entries, plist.Spiff.Entries...)
	return entries
}

func addPlaylistEntries(ctx Context, playlist model.Playlist, entries []spiff.Entry) []spiff.Entry {
	plist, _ := spiff.Unmarshal(playlist.Playlist)
	entries = append(entries, plist.Spiff.Entries...)
	return entries
}

// /music/artists/{id}/{res}
func resolveArtistRef(ctx Context, id, res string, entries []spiff.Entry) ([]spiff.Entry, error) {
	artist, err := ctx.FindArtist(id)
	if err != nil {
		return entries, err
	}
	if res == ResTour {
		return resolveArtistTourRef(ctx, artist, entries)
	}
	v := ArtistView(ctx, artist)
	tracks := resolveArtistTrackList(v, res)
	entries = addTrackEntries(ctx, tracks.Tracks(), entries)
	return entries, nil
}

func resolveArtistTrackList(v *view.Artist, res string) view.TrackList {
	var tracks view.TrackList
	switch res {
	case "deep":
		tracks = v.Deep
	case "popular":
		tracks = v.Popular
	case "radio", "similar":
		tracks = v.Radio
	case "shuffle", "playlist":
		tracks = v.Shuffle
	case "singles":
		tracks = v.Singles
	case "tracks":
		tracks = v.Tracks
	}
	return tracks
}

// /music/releases/{id}/tracks
func resolveReleaseRef(ctx Context, id string, entries []spiff.Entry) ([]spiff.Entry, error) {
	release, err := ctx.FindRelease(id)
	if err != nil {
		return entries, err
	}
	rv := ReleaseView(ctx, release)
	if len(rv.Albums) > 0 {
		entries = addCompilationTrackEntries(ctx, rv.Albums, rv.Tracks, entries)
	} else {
		entries = addTrackEntries(ctx, rv.Tracks, entries)
	}
	return entries, nil
}

// /music/releases/{id}/discs/{first}/tracks or .../discs/{first}-{last}/tracks:
// some of a release's discs, such as one album within a compilation
func resolveReleaseDiscsRef(ctx Context, id, first, last string, entries []spiff.Entry) ([]spiff.Entry, error) {
	release, err := ctx.FindRelease(id)
	if err != nil {
		return entries, err
	}
	from := str.Atoi(first)
	to := from
	if last != "" {
		to = str.Atoi(last)
	}
	if to < from {
		return entries, ErrInvalidDiscs
	}
	var tracks []model.Track
	for _, t := range ctx.FindReleaseTracks(release) {
		if t.DiscNum >= from && t.DiscNum <= to {
			tracks = append(tracks, t)
		}
	}
	if albums := compilationAlbums(ctx.Music(), release); len(albums) > 0 {
		entries = addCompilationTrackEntries(ctx, albums, tracks, entries)
	} else {
		entries = addTrackEntries(ctx, tracks, entries)
	}
	return entries, nil
}

// /music/tracks/{id}
func resolveTrackRef(ctx Context, id string, entries []spiff.Entry) ([]spiff.Entry, error) {
	t, err := ctx.FindTrack(id)
	if err != nil {
		return entries, err
	}
	entries = addTrackEntries(ctx, []model.Track{t}, entries)
	return entries, nil
}

// /music/tracks/{id}/radio
func resolveTrackRadioRef(ctx Context, id string, entries []spiff.Entry) ([]spiff.Entry, error) {
	t, err := ctx.FindTrack(id)
	if err != nil {
		return entries, err
	}
	radio := ctx.Music().TrackRadio(t)
	entries = addTrackEntries(ctx, radio, entries)
	return entries, nil
}

// /movies/{id}
func resolveMovieRef(ctx Context, id string, entries []spiff.Entry) ([]spiff.Entry, error) {
	m, err := ctx.FindMovie(id)
	if err != nil {
		return entries, err
	}
	entries = addMovieEntries(ctx, []model.Movie{m}, entries)
	return entries, nil
}

// /tv/series/{id}
func resolveTVSeriesRef(ctx Context, id string, entries []spiff.Entry) ([]spiff.Entry, error) {
	series, err := ctx.FindTVSeries(id)
	if err != nil {
		return entries, err
	}
	v := TVSeriesView(ctx, series)
	episodes := v.Episodes
	if err != nil {
		return entries, err
	}
	entries = addTVEpisodeEntries(ctx, series, episodes, entries)
	return entries, nil
}

// /tv/episodes/{id}
func resolveTVEpisodeRef(ctx Context, id string, entries []spiff.Entry) ([]spiff.Entry, error) {
	episode, err := ctx.FindTVEpisode(id)
	if err != nil {
		return entries, err
	}
	tvid := fmt.Sprintf("tvid:%d", episode.TVID)
	series, err := ctx.FindTVSeries(tvid)
	if err != nil {
		return entries, err
	}
	episodes := []model.TVEpisode{episode}
	entries = addTVEpisodeEntries(ctx, series, episodes, entries)
	return entries, nil
}

// /podcasts/series/{id}
func resolveSeriesRef(ctx Context, id string, entries []spiff.Entry) ([]spiff.Entry, error) {
	series, err := ctx.FindSeries(id)
	if err != nil {
		return entries, err
	}
	pv := SeriesView(ctx, series)
	episodes := pv.Episodes
	if err != nil {
		return entries, err
	}
	entries = addEpisodeEntries(ctx, series, episodes, entries)
	return entries, nil
}

// /podcasts/episodes/{id}
func resolveEpisodeRef(ctx Context, id string, entries []spiff.Entry) ([]spiff.Entry, error) {
	episode, err := ctx.FindEpisode(id)
	if err != nil {
		return entries, err
	}
	series, err := ctx.FindSeries(episode.SID)
	if err != nil {
		return entries, err
	}
	episodes := []model.Episode{episode}
	entries = addEpisodeEntries(ctx, series, episodes, entries)
	return entries, nil
}

// /music/search?q={q}[&radio=1][&m={match}]
func resolveSearchRef(ctx Context, uri string, entries []spiff.Entry) ([]spiff.Entry, error) {
	u, err := url.Parse(uri)
	if err != nil {
		log.Println(err)
		return entries, err
	}

	tracks := searchTracks(ctx, u)
	if len(tracks) > 0 {
		// prefer tracks
		entries = addTrackEntries(ctx, tracks, entries)
	} else {
		// and next stations
		stations := searchStations(ctx, u)
		if len(stations) > 0 {
			entries = addStationEntries(ctx, stations[0], entries)
		}
	}

	return entries, nil
}

func searchStations(ctx Context, u *url.URL) []model.Station {
	var stations []model.Station
	q := u.Query().Get("q")
	match := u.Query().Get("m")
	if q == "" {
		return stations
	}

	if r := ctx.Radio(); r != nil {
		stations = r.StationsLike(q)
	}

	if match != "" {
		var best []model.Station
		n := str.Atoi(match)
		for _, s := range stations {
			if strings.EqualFold(s.Name, q) ||
				strings.EqualFold(s.Creator, q) {
				best = append(best, s)
				if len(best) == n {
					break
				}
			}
		}
		stations = best
	}

	return stations
}

func searchTracks(ctx Context, u *url.URL) []model.Track {
	var tracks []model.Track
	q := u.Query().Get("q")
	radio := u.Query().Get("radio") != ""
	match := u.Query().Get("m")
	if q == "" {
		return tracks
	}
	limit := ctx.Config().Music.SearchLimit
	if radio {
		limit = ctx.Config().Music.RadioSearchLimit
	}
	tracks = ctx.Music().Search(q, limit)

	if match != "" {
		var best []model.Track
		n := str.Atoi(match)
		for _, t := range tracks {
			// prefer exact track title hits
			if strings.EqualFold(t.Title, q) {
				best = append(best, t)
				if len(best) == n {
					break
				}
			}
		}
		if len(best) == 0 {
			// next prefer exact release title hits
			for _, t := range tracks {
				if strings.EqualFold(t.ReleaseTitle, q) ||
					strings.EqualFold(t.Release, q) {
					best = append(best, t)
					if len(best) == n {
						break
					}
				}
			}
		}
		if len(best) == 0 {
			// next prefer exact track artist hits
			for _, t := range tracks {
				if strings.EqualFold(t.TrackArtist, q) {
					best = append(best, t)
					if len(best) == n {
						break
					}
				}
			}
		}
		tracks = best
	}

	if radio {
		tracks = music.Shuffle(tracks)
		limit := ctx.Config().Music.RadioLimit
		if len(tracks) > limit {
			tracks = tracks[:limit]
		}
	}

	return tracks
}

// /music/stations/{id,name}
func resolveStationRef(ctx Context, id string, entries []spiff.Entry) ([]spiff.Entry, error) {
	s, err := ctx.FindStation(id)
	if err != nil {
		s, err = ctx.FindStation("name:" + id)
		if err != nil {
			return entries, err
		}
	}
	entries = addStationEntries(ctx, s, entries)
	return entries, nil
}

// /music/playlists/{id,name}
func resolvePlaylistRef(ctx Context, id string, entries []spiff.Entry) ([]spiff.Entry, error) {
	// note that FindPlaylist checks ctx user
	p, err := ctx.FindPlaylist(id)
	if err != nil {
		p, err = ctx.FindPlaylist("name:" + id)
		if err != nil {
			return entries, err
		}
	}
	entries = addPlaylistEntries(ctx, p, entries)
	return entries, nil
}

// ref is a json encoded array of ContentDescription records. The result of
// this is intended to be a list of locations to the same stream encoded in
// different formats and allow the client to chose the best source.
//
// TODO - ideally the entries should include the source ContentType but
// currently there's no field for this in spiff. Clients can use the extension
// (aac, mp3, etc.) to determine ContentType for now.
func resolveSourceRef(ctx Context, s *model.Station, entries []spiff.Entry) ([]spiff.Entry, error) {
	var locations []string
	var sizes []int64
	var sources []config.ContentDescription
	json.Unmarshal([]byte(s.Source), &sources)

	queue := make(chan string, len(sources))
	for _, src := range sources {
		if strings.HasSuffix(src.URL, ".pls") {
			queue <- src.URL
		} else {
			locations = append(locations, src.URL)
			sizes = append(sizes, -1)
		}
	}

	count := len(queue)
	if count > 0 {
		// fetch many playlists concurrently and collect results and
		// errors
		results := make(chan pls.Playlist)
		errors := make(chan error)
		client := ctx.Config().NewGetter()
		for range count {
			go func(url string) {
				result, err := client.GetPLS(url)
				if err != nil {
					errors <- err
				} else {
					results <- result
				}
			}(<-queue)
		}
		for range count {
			select {
			case result := <-results:
				if len(result.Entries) > 0 {
					// TODO use the first pls entry for now
					locations = append(locations, result.Entries[0].File)
					sizes = append(sizes, int64(result.Entries[0].Length))
				}
			case err := <-errors:
				log.Printf("GetPLS err %s\n", err)
			}
		}
	}

	entries = append(entries, spiff.Entry{
		Creator:    s.Creator,
		Album:      s.Name,
		Title:      s.Name,
		Image:      s.Image,
		Background: "", // TODO no bg for stations yet
		Location:   locations,
		Size:       sizes,
		Identifier: []string{},
		Date:       date.FormatJson(time.Now()),
	})

	return entries, nil
}

// /activity/tracks
func resolveActivityTracksRef(ctx Context, entries []spiff.Entry) ([]spiff.Entry, error) {
	end := time.Now()
	start := end.AddDate(0, -1, 0)
	v := TrackHistoryView(ctx, date.NewDateRange(start, end))
	var tracks []model.Track
	// TODO only recent is supported for now
	for _, t := range v.Tracks {
		tracks = append(tracks, t.Track)
	}
	entries = addTrackEntries(ctx, tracks, entries)
	return entries, nil
}

// /favorite/tracks
func resolveFavoriteTracksRef(ctx Context, entries []spiff.Entry) ([]spiff.Entry, error) {
	v := FavoriteTracksView(ctx)
	entries = addTrackEntries(ctx, v.Tracks, entries)
	return entries, nil
}

// /favorite/artists/{res}
func resolveFavoriteArtistTracksRef(ctx Context, res string, entries []spiff.Entry) ([]spiff.Entry, error) {
	v := FavoriteArtistsView(ctx)
	var tracks []model.Track
	// build list of tracks for each favorite artist
	for _, a := range v.Artists {
		av := ArtistView(ctx, a)
		trackList := resolveArtistTrackList(av, res)
		tracks = append(tracks, trackList.Tracks()...)
	}
	// shuffle then reduce
	tracks = music.Shuffle(tracks)
	limit := ctx.Config().Favorite.ArtistsTracksLimit
	if len(tracks) > limit {
		tracks = tracks[:limit]
	}
	entries = addTrackEntries(ctx, tracks, entries)
	return entries, nil
}

// liveStationLimit is how many scheduled tracks a live station's playlist
// has, about six hours.
const liveStationLimit = 100

func liveStationEntries(ctx Context, s *model.Station, now time.Time) []spiff.Entry {
	entries := []spiff.Entry{}
	r := ctx.Radio()
	if r == nil {
		return entries
	}
	m := ctx.Music()
	if err := r.ExtendDue(now, radio.NewLibrary(m)); err != nil {
		log.Println(err)
	}
	for _, rt := range r.StationSchedule(s.Name, now, now.Add(r.Horizon())) {
		t, err := m.LookupRID(rt.RID)
		if err != nil {
			continue
		}
		entries = append(entries, trackEntry(ctx, t))
		if len(entries) == liveStationLimit {
			break
		}
	}
	return entries
}

func RefreshStation(ctx Context, s *model.Station) *spiff.Playlist {
	plist := spiff.NewPlaylist(spiff.TypeMusic)
	plist.Spiff.Location = fmt.Sprintf("/api/radio/%d", s.ID)
	plist.Spiff.Title = s.Name
	plist.Spiff.Image = s.Image
	plist.Spiff.Background = "" // todo no station bg
	plist.Spiff.Creator = s.Creator
	plist.Spiff.Date = date.FormatJson(time.Now())

	switch s.Type {
	case radio.TypeStream:
		plist.Type = spiff.TypeStream
		entries, err := resolveSourceRef(ctx, s, []spiff.Entry{})
		if err != nil {
			log.Printf("src error %s\n", err)
			return nil
		}
		plist.Spiff.Entries = entries
	case radio.TypeLive:
		// the schedule from the current track on, for players that can't
		// follow it live
		plist.Spiff.Entries = liveStationEntries(ctx, s, time.Now())
	default:
		plist.Spiff.Entries = []spiff.Entry{}
	}

	return plist
}

var (
	artistsRegexp               = regexp.MustCompile(`^/music/artists/([0-9a-zA-Z-]+)/([\w]+)$`)
	releasesRegexp              = regexp.MustCompile(`^/music/releases/([0-9a-zA-Z-]+)/tracks$`)
	releaseDiscsRegexp          = regexp.MustCompile(`^/music/releases/([0-9a-zA-Z-]+)/discs/([0-9]+)(?:-([0-9]+))?/tracks$`)
	tracksRegexp                = regexp.MustCompile(`^/music/tracks/([\d]+)$`)
	trackRadioRegexp            = regexp.MustCompile(`^/music/tracks/([\d]+)/radio$`)
	searchRegexp                = regexp.MustCompile(`^/music/search.*`)
	stationsRegexp              = regexp.MustCompile(`^/music/stations/([\w ]+)$`)
	playlistsRegexp             = regexp.MustCompile(`^/music/playlists/([\w ]+)$`)
	moviesRegexp                = regexp.MustCompile(`^/movies/([\d]+)$`)
	tvSeriesRegexp              = regexp.MustCompile(`^/tv/series/([\d]+)$`)
	tvEpisodesRegexp            = regexp.MustCompile(`^/tv/episodes/([\d]+)$`)
	seriesRegexp                = regexp.MustCompile(`^/podcasts/series/([\d]+)$`)
	episodesRegexp              = regexp.MustCompile(`^/podcasts/episodes/([\d]+)$`)
	recentTracksRegexp          = regexp.MustCompile(`^/activity/tracks$`)
	favoriteTracksRegexp        = regexp.MustCompile(`^/favorite/tracks$`)
	favoriteArtistTracksRegexp = regexp.MustCompile(`^/favorite/artists/([\w ]+)$`)
)

func Resolve(ctx Context, plist *spiff.Playlist) (err error) {
	entries := []spiff.Entry{}
	for _, e := range plist.Spiff.Entries {
		if e.Ref == "" {
			entries = append(entries, e)
			continue
		}

		pathRef := e.Ref

		matches := artistsRegexp.FindStringSubmatch(pathRef)
		if matches != nil {
			entries, err = resolveArtistRef(ctx, matches[1], matches[2], entries)
			if err != nil {
				return err
			}
			continue
		}

		matches = setlistsRegexp.FindStringSubmatch(pathRef)
		if matches != nil {
			entries, err = resolveSetlistRef(ctx, matches[1], entries)
			if err != nil {
				return err
			}
			continue
		}

		matches = releasesRegexp.FindStringSubmatch(pathRef)
		if matches != nil {
			entries, err = resolveReleaseRef(ctx, matches[1], entries)
			if err != nil {
				return err
			}
			continue
		}

		matches = releaseDiscsRegexp.FindStringSubmatch(pathRef)
		if matches != nil {
			entries, err = resolveReleaseDiscsRef(ctx, matches[1], matches[2], matches[3], entries)
			if err != nil {
				return err
			}
			continue
		}

		matches = tracksRegexp.FindStringSubmatch(pathRef)
		if matches != nil {
			entries, err = resolveTrackRef(ctx, matches[1], entries)
			if err != nil {
				return err
			}
			continue
		}

		matches = trackRadioRegexp.FindStringSubmatch(pathRef)
		if matches != nil {
			entries, err = resolveTrackRadioRef(ctx, matches[1], entries)
			if err != nil {
				return err
			}
			continue
		}

		if searchRegexp.MatchString(pathRef) {
			entries, err = resolveSearchRef(ctx, pathRef, entries)
			if err != nil {
				return err
			}
			continue
		}

		matches = stationsRegexp.FindStringSubmatch(pathRef)
		if matches != nil {
			entries, err = resolveStationRef(ctx, matches[1], entries)
			if err != nil {
				return err
			}
			continue
		}

		matches = playlistsRegexp.FindStringSubmatch(pathRef)
		if matches != nil {
			entries, err = resolvePlaylistRef(ctx, matches[1], entries)
			if err != nil {
				return err
			}
			continue
		}

		matches = moviesRegexp.FindStringSubmatch(pathRef)
		if matches != nil {
			entries, err = resolveMovieRef(ctx, matches[1], entries)
			if err != nil {
				return err
			}
			continue
		}

		matches = tvSeriesRegexp.FindStringSubmatch(pathRef)
		if matches != nil {
			entries, err = resolveTVSeriesRef(ctx, matches[1], entries)
			if err != nil {
				return err
			}
			continue
		}

		matches = tvEpisodesRegexp.FindStringSubmatch(pathRef)
		if matches != nil {
			entries, err = resolveTVEpisodeRef(ctx, matches[1], entries)
			if err != nil {
				return err
			}
			continue
		}

		matches = seriesRegexp.FindStringSubmatch(pathRef)
		if matches != nil {
			entries, err = resolveSeriesRef(ctx, matches[1], entries)
			if err != nil {
				return err
			}
			continue
		}

		matches = episodesRegexp.FindStringSubmatch(pathRef)
		if matches != nil {
			entries, err = resolveEpisodeRef(ctx, matches[1], entries)
			if err != nil {
				return err
			}
			continue
		}

		matches = recentTracksRegexp.FindStringSubmatch(pathRef)
		if matches != nil {
			entries, err = resolveActivityTracksRef(ctx, entries)
			if err != nil {
				return err
			}
			continue
		}

		matches = favoriteTracksRegexp.FindStringSubmatch(pathRef)
		if matches != nil {
			entries, err = resolveFavoriteTracksRef(ctx, entries)
			if err != nil {
				return err
			}
			continue
		}

		matches = favoriteArtistTracksRegexp.FindStringSubmatch(pathRef)
		if matches != nil {
			entries, err = resolveFavoriteArtistTracksRef(ctx, matches[1], entries)
			if err != nil {
				return err
			}
			continue
		}
	}

	plist.Spiff.Entries = entries
	dedup(plist)

	return nil
}

func dedup(plist *spiff.Playlist) {
	seen := make(map[string]struct{}, plist.Length())
	i := 0
	for _, v := range plist.Spiff.Entries {
		if len(v.Identifier) > 0 {
			if _, ok := seen[v.Identifier[0]]; ok {
				continue
			}
			seen[v.Identifier[0]] = struct{}{}
		}
		plist.Spiff.Entries[i] = v
		i++
	}
	plist.Spiff.Entries = plist.Spiff.Entries[:i]
}

func ResolveArtistPlaylist(ctx Context, v *view.Artist, path, nref string) *spiff.Playlist {
	// /music/artists/{id}/{resource}
	parts := strings.Split(nref, "/")
	res := parts[4]
	trackList := resolveArtistTrackList(v, res)

	plist := spiff.NewPlaylist(spiff.TypeMusic)
	plist.Spiff.Location = path
	plist.Spiff.Creator = v.Artist.Name
	plist.Spiff.Title = trackList.Title
	plist.Spiff.Image = v.Image
	plist.Spiff.Background = v.Artist.Background
	plist.Spiff.Date = date.FormatJson(time.Now())
	if trackList.Tracks != nil {
		plist.Spiff.Entries = addTrackEntries(ctx, trackList.Tracks(), plist.Spiff.Entries)
	}
	return plist
}

func ResolveReleasePlaylist(ctx Context, v *view.Release, path string) *spiff.Playlist {
	// /music/release/{id}
	plist := spiff.NewPlaylist(spiff.TypeMusic)
	plist.Spiff.Location = path
	plist.Spiff.Creator = v.Release.Artist
	plist.Spiff.Title = v.Release.Name
	plist.Spiff.Image = v.Image
	plist.Spiff.Background = v.Background
	plist.Spiff.Date = date.FormatJson(v.Release.Date)
	if len(v.Albums) > 0 {
		plist.Spiff.Entries = addCompilationTrackEntries(ctx, v.Albums, v.Tracks, plist.Spiff.Entries)
	} else {
		plist.Spiff.Entries = addTrackEntries(ctx, v.Tracks, plist.Spiff.Entries)
	}
	return plist
}

func ResolveMoviePlaylist(ctx Context, v *view.Movie, path string) *spiff.Playlist {
	// /movies/{id}
	var directing []string
	for _, p := range v.Directing {
		directing = append(directing, p.Name)
	}
	plist := spiff.NewPlaylist(spiff.TypeVideo)
	plist.Spiff.Location = path
	plist.Spiff.Creator = strings.Join(directing, " \u2022 ")
	plist.Spiff.Title = v.Movie.Title
	plist.Spiff.Image = ctx.MovieImage(v.Movie)
	plist.Spiff.Date = date.FormatJson(v.Movie.Date)
	plist.Spiff.Entries = []spiff.Entry{
		movieEntry(ctx, v.Movie),
	}
	return plist
}

func ResolveTVSeriesPlaylist(ctx Context, v *view.TVSeries, path string) *spiff.Playlist {
	// /tv/series/{id}
	plist := spiff.NewPlaylist(spiff.TypeVideo)
	plist.Spiff.Location = path
	plist.Spiff.Creator = "TBD directors"
	plist.Spiff.Title = v.Series.Name
	plist.Spiff.Image = ctx.TVSeriesImage(v.Series)
	plist.Spiff.Background = ctx.TVSeriesBackground(v.Series)
	plist.Spiff.Date = date.FormatJson(v.Series.Date)
	plist.Spiff.Entries = addTVEpisodeEntries(ctx, v.Series, v.Episodes, plist.Spiff.Entries)
	return plist
}

func ResolveTVSeriesEpisodePlaylist(ctx Context, series *view.TVSeries,
	v *view.TVEpisode, path string) *spiff.Playlist {
	// /tv/episodes/{id}
	plist := spiff.NewPlaylist(spiff.TypeVideo)
	plist.Spiff.Location = path
	plist.Spiff.Creator = "TBD directors"
	plist.Spiff.Title = v.Episode.Name
	plist.Spiff.Image = ctx.TVEpisodeImage(v.Episode)
	plist.Spiff.Background = "" // todo no episode bg
	plist.Spiff.Date = date.FormatJson(v.Episode.Date)
	plist.Spiff.Entries = []spiff.Entry{
		tvEpisodeEntry(ctx, series.Series, v.Episode),
	}
	return plist
}

func ResolveSeriesPlaylist(ctx Context, v *view.Series, path string) *spiff.Playlist {
	// /podcasts/series/{id}
	plist := spiff.NewPlaylist(spiff.TypePodcast)
	plist.Spiff.Location = path
	plist.Spiff.Creator = v.Series.Author
	plist.Spiff.Title = v.Series.Title
	plist.Spiff.Image = v.Series.Image
	plist.Spiff.Background = "" // todo no podcast bg
	plist.Spiff.Date = date.FormatJson(v.Series.Date)
	plist.Spiff.Entries = addEpisodeEntries(ctx, v.Series, v.Episodes, plist.Spiff.Entries)
	return plist
}

func ResolveSeriesEpisodePlaylist(ctx Context, series *view.Series,
	v *view.Episode, path string) *spiff.Playlist {
	// /podcasts/episodes/{id}
	plist := spiff.NewPlaylist(spiff.TypePodcast)
	plist.Spiff.Location = path
	plist.Spiff.Creator = series.Series.Author
	plist.Spiff.Title = v.Episode.Title
	plist.Spiff.Image = ctx.EpisodeImage(v.Episode)
	plist.Spiff.Background = "" // todo not podcast episode bg
	plist.Spiff.Date = date.FormatJson(v.Episode.Date)
	plist.Spiff.Entries = []spiff.Entry{
		episodeEntry(ctx, series.Series, v.Episode),
	}
	return plist
}

func joinUnique(names []string) string {
	slices.Sort(names)
	return strings.Join(slices.Compact(names), " \u2022 ")
}

func creators(tracks []model.Track) string {
	names := make([]string, len(tracks))
	for i, t := range tracks {
		names[i] = t.Artist
	}
	return joinUnique(names)
}

func entryCreators(entries []spiff.Entry) string {
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Creator
	}
	return joinUnique(names)
}

func ResolveActivityTracksPlaylist(ctx Context, v *view.TrackStats, res, path string) *spiff.Playlist {
	var tracks []model.Track
	for _, t := range v.Tracks {
		tracks = append(tracks, t.Track)
	}

	image := ""
	for _, t := range tracks {
		img := ctx.TrackImage(t)
		if img != "" {
			image = img
			break
		}
	}
	background := ""
	for _, t := range tracks {
		bg := ctx.TrackBackground(t)
		if bg != "" {
			background = bg
			break
		}
	}

	title := ""
	switch res {
	case "popular":
		title = ctx.Config().Activity.TopTracksTitle
	case "recent":
		title = ctx.Config().Activity.RecentTracksTitle
	}

	plist := spiff.NewPlaylist(spiff.TypeMusic)
	plist.Spiff.Location = path
	plist.Spiff.Creator = creators(tracks)
	plist.Spiff.Title = title
	plist.Spiff.Image = image
	plist.Spiff.Background = background
	plist.Spiff.Date = date.FormatJson(time.Now())
	plist.Spiff.Entries = addTrackEntries(ctx, tracks, plist.Spiff.Entries)
	return plist
}

func ResolveTrackPlaylist(ctx Context, track model.Track, path string) *spiff.Playlist {
	// /music/tracks/{id}/playlist
	tracks := ctx.Music().TrackRadio(track)

	plist := spiff.NewPlaylist(spiff.TypeMusic)
	plist.Spiff.Location = path
	plist.Spiff.Creator = creators(tracks)
	plist.Spiff.Title = fmt.Sprintf("%s \u2013 Radio", track.Title)
	plist.Spiff.Image = ctx.TrackImage(track)
	plist.Spiff.Background = ctx.TrackBackground(track)
	plist.Spiff.Date = date.FormatJson(time.Now())
	plist.Spiff.Entries = addTrackEntries(ctx, tracks, plist.Spiff.Entries)
	return plist
}

func ResolveFavoriteTracksPlaylist(ctx Context, favorite *view.FavoriteTracks, path string) *spiff.Playlist {
	tracks := favorite.Tracks

	image := ""
	for _, t := range tracks {
		img := ctx.TrackImage(t)
		if img != "" {
			image = img
			break
		}
	}
	background := ""
	for _, t := range tracks {
		bg := ctx.TrackBackground(t)
		if bg != "" {
			background = bg
			break
		}
	}

	plist := spiff.NewPlaylist(spiff.TypeMusic)
	plist.Spiff.Location = path
	plist.Spiff.Creator = creators(tracks)
	plist.Spiff.Title = "Favorite Tracks"
	plist.Spiff.Image = image
	plist.Spiff.Background = background
	plist.Spiff.Date = date.FormatJson(time.Now())
	plist.Spiff.Entries = addTrackEntries(ctx, tracks, plist.Spiff.Entries)
	return plist
}

func ResolveFavoriteArtistTracksPlaylist(ctx Context, favorite *view.FavoriteArtists, path, res string) *spiff.Playlist {
	var entries []spiff.Entry
	entries, _ = resolveFavoriteArtistTracksRef(ctx, res, entries)

	image := ""
	for _, t := range entries {
		img := t.Image
		if img != "" {
			image = img
			break
		}
	}
	background := ""
	for _, t := range entries {
		bg := t.Background
		if bg != "" {
			background = bg
			break
		}
	}

	plist := spiff.NewPlaylist(spiff.TypeMusic)
	plist.Spiff.Location = path
	plist.Spiff.Creator = entryCreators(entries)
	plist.Spiff.Title = "Favorite Tracks"
	plist.Spiff.Image = image
	plist.Spiff.Background = background
	plist.Spiff.Date = date.FormatJson(time.Now())
	plist.Spiff.Entries = entries
	return plist
}
