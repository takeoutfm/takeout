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
	"fmt"
	"slices"
	"strings"
	"time"

	"takeoutfm.dev/takeout/internal/guide"
	"takeoutfm.dev/takeout/internal/music"
	"takeoutfm.dev/takeout/internal/people"
	"takeoutfm.dev/takeout/internal/radio"
	"takeoutfm.dev/takeout/lib/date"
	"takeoutfm.dev/takeout/lib/log"
	"takeoutfm.dev/takeout/model"

	. "takeoutfm.dev/takeout/view"
)

func IndexView(ctx Context) *Index {
	view := &Index{}
	view.Time = time.Now().UnixMilli()
	view.HasMusic = ctx.Music().HasMusic()
	view.HasMovies = ctx.Film().HasMovies()
	view.HasShows = ctx.TV().HasShows()
	view.HasPodcasts = ctx.Podcast().HasPodcasts()
	view.HasPlaylists = ctx.Music().HasPlaylists(ctx.User())
	view.HasRecommendMovies = ctx.Film().HasRecommendations()
	view.HasGuide = ctx.Guide() != nil && ctx.Guide().HasGuide()
	view.HasSetlists = ctx.Music().SetlistEnabled()
	view.MovieGenres = ctx.Film().MovieGenres()
	return view
}

func HomeView(ctx Context) *Home {
	view := &Home{}
	m := ctx.Music()
	f := ctx.Film()
	p := ctx.Podcast()
	tv := ctx.TV()

	view.AddedReleases = m.RecentlyAdded()
	view.NewReleases = m.RecentlyReleased()
	view.AddedMovies = f.RecentlyAdded()
	view.NewMovies = f.RecentlyReleased()
	view.RecommendMovies = f.Recommend()
	view.NewEpisodes = p.RecentEpisodes()
	view.AddedTVEpisodes = tv.AddedTVEpisodes()

	return view
}

func ArtistsView(ctx Context) *Artists {
	view := &Artists{}
	view.Artists = ctx.Music().Artists()
	return view
}

func ArtistView(ctx Context, artist model.Artist) *Artist {
	m := ctx.Music()
	view := &Artist{}
	view.Artist = artist
	view.Releases = m.ArtistReleases(artist)
	view.Similar = m.SimilarArtists(artist)
	view.Image = m.ArtistImage(artist)
	view.Background = m.ArtistBackground(artist)
	view.IsFavorite = ctx.Favorite().IsFavoriteArtist(ctx, artist)
	view.HasSetlists = artist.ARID != "" && m.SetlistEnabled()
	view.Popular = TrackList{
		Title: fmt.Sprintf("%s \u2013 Popular", artist.Name),
		Tracks: func() []model.Track {
			tracks := m.ArtistPopularTracks(artist, ctx.Config().Music.PopularLimit)
			return tracks
		},
	}
	view.Singles = TrackList{
		Title: fmt.Sprintf("%s \u2013 Singles", artist.Name),
		Tracks: func() []model.Track {
			tracks := m.ArtistSingleTracks(artist, ctx.Config().Music.SinglesLimit)
			return tracks
		},
	}
	view.Deep = TrackList{
		Title: fmt.Sprintf("%s \u2013 Deep Tracks", artist.Name),
		Tracks: func() []model.Track {
			return m.ArtistDeep(artist, ctx.Config().Music.RadioLimit)
		},
	}
	view.Radio = TrackList{
		Title: fmt.Sprintf("%s \u2013 Radio", artist.Name),
		Tracks: func() []model.Track {
			return m.ArtistRadio(artist)
		},
	}
	view.Shuffle = TrackList{
		Title: fmt.Sprintf("%s \u2013 Shuffle", artist.Name),
		Tracks: func() []model.Track {
			return m.ArtistShuffle(artist, ctx.Config().Music.RadioLimit)
		},
	}
	view.Tracks = TrackList{
		Title: fmt.Sprintf("%s \u2013 Tracks", artist.Name),
		Tracks: func() []model.Track {
			return m.ArtistTracks(artist)
		},
	}
	return view
}

func PopularView(ctx Context, artist model.Artist) *Popular {
	m := ctx.Music()
	view := &Popular{}
	view.Artist = artist
	view.Popular = m.ArtistPopularTracks(artist)
	limit := ctx.Config().Music.PopularLimit
	if len(view.Popular) > limit {
		view.Popular = view.Popular[:limit]
	}
	return view
}

func SinglesView(ctx Context, artist model.Artist) *Singles {
	m := ctx.Music()
	view := &Singles{}
	view.Artist = artist
	view.Singles = m.ArtistSingleTracks(artist)
	limit := ctx.Config().Music.SinglesLimit
	if len(view.Singles) > limit {
		view.Singles = view.Singles[:limit]
	}
	return view
}

func WantListView(ctx Context, artist model.Artist) *WantList {
	m := ctx.Music()
	view := &WantList{}
	view.Artist = artist
	view.Releases = m.WantArtistReleases(artist)
	return view
}

func ReleaseView(ctx Context, release model.Release) *Release {
	m := ctx.Music()
	view := &Release{}
	view.Release = release
	artist, err := m.Artist(release.Artist)
	if err == nil {
		view.Artist = artist
	}
	view.Tracks = ctx.FindReleaseTracks(release)
	view.Singles = m.ReleaseSingles(release)
	view.Popular = m.ReleasePopular(release)
	view.Similar = m.SimilarReleases(view.Artist, release)
	view.Image = music.CoverSmall(release)
	view.Background = m.ArtistBackground(view.Artist)
	view.Albums = compilationAlbums(m, release)
	return view
}

// compilationAlbums are the albums sync found within a compilation, each with
// the release it matched. Other releases have none and cost no query.
func compilationAlbums(m *music.Music, release model.Release) []CompilationAlbum {
	if release.SecondaryType != "Compilation" || release.DiscCount < 2 {
		return nil
	}
	albums := m.CompilationAlbums(release)
	if len(albums) == 0 {
		return nil
	}
	releases := m.CompilationAlbumReleases(release)
	var result []CompilationAlbum
	for _, a := range albums {
		r, ok := releases[a.AlbumREID]
		if !ok {
			continue // gone since the last sync
		}
		result = append(result, CompilationAlbum{
			Disc:      a.Disc,
			DiscCount: a.DiscCount,
			Release:   r,
		})
	}
	return result
}

func SearchView(ctx Context, query string) *Search {
	m := ctx.Music()
	f := ctx.Film()
	p := ctx.Podcast()
	tv := ctx.TV()
	view := &Search{}
	artists, releases, _ := m.Query(query)
	view.Artists = artists
	view.Releases = releases
	view.Stations = searchRadio(ctx, query)
	view.Query = query
	view.Tracks = m.Search(query)
	view.Movies = f.Search(query)
	view.Series, view.Episodes = p.Search(query)
	view.TVEpisodes = tv.Search(query)
	view.Hits = len(view.Artists) +
		len(view.Releases) +
		len(view.Stations) +
		len(view.Tracks) +
		len(view.Movies) +
		len(view.Series) +
		len(view.Episodes) +
		len(view.TVEpisodes)
	return view
}

// searchRadio returns the stations matching a search query: all of it, or
// the terms of a "radio:" or "station:" query. Other fields match none.
func searchRadio(ctx Context, query string) []model.Station {
	r := ctx.Radio()
	if r == nil {
		return nil
	}
	if field, terms, ok := strings.Cut(query, ":"); ok {
		switch strings.TrimPrefix(field, "+") {
		case "radio", "station":
			query = terms
		default:
			return nil
		}
	}
	query = strings.Trim(query, `"'`)
	if query == "" {
		return nil
	}
	return r.StationsLike(query)
}

func RadioView(ctx Context) *Radio {
	view := &Radio{Live: []model.Station{}, Stream: []model.Station{}}
	if r := ctx.Radio(); r != nil {
		view.Live = append(view.Live, r.Live()...)
		view.Stream = append(view.Stream, r.Streams()...)
	}
	return view
}

func MoviesView(ctx Context) *Movies {
	f := ctx.Film()
	view := &Movies{}
	view.Movies = f.Movies()
	return view
}

func MovieView(ctx Context, m model.Movie) *Movie {
	f := ctx.Film()
	view := &Movie{}
	view.Movie = m
	view.Location = ctx.LocateMovie(m)
	collections := f.MovieCollections(m)
	if len(collections) > 0 {
		view.Collection = collections[0]
		view.Other = f.CollectionMovies(collections[0])
		if len(view.Other) == 1 && view.Other[0].ID == m.ID {
			// collection is just this movie so remove
			view.Other = view.Other[1:]
		}
	}
	view.Cast = f.Cast(m)
	view.Crew = f.Crew(m)

	billing := people.NewBilling(view.Cast, view.Crew)
	view.Directing = billing.Directors
	view.Starring = billing.Actors

	view.Genres = f.Genres(m)
	view.Keywords = f.Keywords(m)
	view.Vote = int(m.VoteAverage * 10)
	view.VoteCount = m.VoteCount
	view.Trailers = f.MovieTrailers(m)
	view.IsFavorite = ctx.Favorite().IsFavoriteMovie(ctx, m)
	return view
}

func ProfileView(ctx Context, p model.Person) *Profile {
	f := ctx.Film()
	tv := ctx.TV()
	view := &Profile{}
	view.Person = p
	view.Movies.Directing = f.Directing(p)
	view.Movies.Starring = f.Starring(p)
	view.Movies.Writing = f.Writing(p)
	view.Shows.Directing = tv.SeriesDirecting(p)
	view.Shows.Starring = tv.SeriesStarring(p)
	view.Shows.Writing = tv.SeriesWriting(p)
	fmt.Printf("%+v\n", view)
	return view
}

func GenreView(ctx Context, name string) *Genre {
	f := ctx.Film()
	view := &Genre{}
	view.Name = name
	view.Movies = f.Genre(name)
	return view
}

func KeywordView(ctx Context, name string) *Keyword {
	f := ctx.Film()
	view := &Keyword{}
	view.Name = name
	view.Movies = f.Keyword(name)
	return view
}

func TVListView(ctx Context) *TVList {
	tv := ctx.TV()
	view := &TVList{}
	view.Series = tv.Series()
	view.Episodes = tv.Episodes()
	return view
}

func TVShowsView(ctx Context) *TVShows {
	tv := ctx.TV()
	view := &TVShows{}
	view.Series = tv.Series()
	return view
}

func TVSeriesView(ctx Context, s model.TVSeries) *TVSeries {
	tv := ctx.TV()
	view := &TVSeries{}
	view.Series = s
	view.Episodes = tv.SeriesEpisodes(s)
	view.Cast = tv.SeriesCast(s)
	view.Crew = tv.SeriesCrew(s)

	billing := people.NewBilling(view.Cast, view.Crew)
	view.Directing = billing.Directors
	view.Starring = billing.Actors
	view.Writing = billing.Writers

	view.Keywords = tv.Keywords(s)
	view.Genres = tv.Genres(s)
	view.Vote = int(s.VoteAverage * 10)
	view.VoteCount = s.VoteCount
	view.IsFavorite = ctx.Favorite().IsFavoriteTVSeries(ctx, s)
	return view
}

func TVEpisodeView(ctx Context, e model.TVEpisode) *TVEpisode {
	tv := ctx.TV()
	view := &TVEpisode{}
	view.Episode = e
	view.Location = ctx.LocateTVEpisode(e)
	series, _ := tv.LookupTVID(int(e.TVID))
	view.Series = series
	view.Cast = tv.EpisodeCast(e)
	view.Crew = tv.EpisodeCrew(e)

	billing := people.NewBilling(view.Cast, view.Crew)
	view.Directing = billing.Directors
	view.Starring = billing.Actors
	view.Writing = billing.Writers

	view.Vote = int(e.VoteAverage * 10)
	view.VoteCount = e.VoteCount
	return view
}

func PodcastsView(ctx Context) *Podcasts {
	p := ctx.Podcast()
	view := &Podcasts{}
	view.Series = p.Series()
	return view
}

func PodcastsSubscribedView(ctx Context) *Podcasts {
	p := ctx.Podcast()
	view := &Podcasts{}
	view.Series = p.SeriesFor(ctx.User().Name)
	return view
}

func SeriesView(ctx Context, s model.Series) *Series {
	view := &Series{}
	view.Series = s
	view.Episodes = ctx.FindSeriesEpisodes(s)
	limit := ctx.Config().Podcast.EpisodeLimit
	if len(view.Episodes) > limit {
		view.Episodes = view.Episodes[:limit]
	}
	return view
}

func EpisodeView(ctx Context, e model.Episode) *Episode {
	view := &Episode{}
	view.Episode = e
	return view
}

func ProgressView(ctx Context) *Progress {
	view := &Progress{}
	view.Offsets = ctx.Progress().Offsets(ctx.User())
	return view
}

func OffsetView(ctx Context, offset model.Offset) *Offset {
	view := &Offset{}
	view.Offset = offset
	return view
}

func TrackStatsView(ctx Context, interval string, d date.DateRange) *TrackStats {
	view := &TrackStats{}
	tracks := ctx.Activity().TopTracks(ctx, d.Start, d.End)
	view.Interval = interval
	view.Tracks = tracks
	view.Artists = ctx.Activity().TopArtists(ctx, tracks)
	view.Releases = ctx.Activity().TopReleases(ctx, tracks)
	view.ArtistCount = len(view.Artists)
	view.ReleaseCount = len(view.Releases)
	view.TrackCount = len(tracks)
	for _, t := range tracks {
		view.ListenCount += t.Count
	}
	return view
}

func TrackHistoryView(ctx Context, d date.DateRange) *TrackHistory {
	view := &TrackHistory{}
	view.Tracks = ctx.Activity().Tracks(ctx, d.Start, d.End)
	return view
}

func TrackDayCountsView(ctx Context, d date.DateRange) *TrackCounts {
	return ctx.Activity().TrackDayCounts(ctx, d)
}

func TrackMonthCountsView(ctx Context, d date.DateRange) *TrackCounts {
	return ctx.Activity().TrackMonthCounts(ctx, d)
}

// func ActivityMoviesView(ctx Context, start, end time.Time) *ActivityMovies {
// 	view := &ActivityMovies{}
// 	view.Movies = ctx.Activity().Movies(ctx, start, end)
// 	return view
// }

// func ActivityReleasesView(ctx Context, start, end time.Time) *ActivityReleases {
// 	view := &ActivityReleases{}
// 	view.Releases = ctx.Activity().Releases(ctx, start, end)
// 	return view
// }

func PlaylistView(ctx Context, playlist model.Playlist) *Playlist {
	return NewPlaylist(playlist)
}

func PlaylistsView(ctx Context, playlists []model.Playlist) *Playlists {
	view := &Playlists{}
	list := make([]Playlist, len(playlists))
	for i := range playlists {
		list[i] = *NewPlaylist(playlists[i])
	}
	view.Playlists = list
	return view
}

func FavoriteView(ctx Context) *Favorite {
	fav := ctx.Favorite()
	view := &Favorite{}
	view.Artists = fav.Artists(ctx)
	view.Movies = fav.Movies(ctx)
	view.Shows = fav.Shows(ctx)
	view.Tracks = fav.Tracks(ctx)
	return view
}

func FavoriteArtistsView(ctx Context) *FavoriteArtists {
	fav := ctx.Favorite()
	return &FavoriteArtists{Artists: fav.Artists(ctx)}
}

// func FavoriteMoviesView(ctx Context) *Favorite {
// 	fav := ctx.Favorite()
// 	return &Favorite{Movies: fav.Movies(ctx)}
// }

// func FavoriteTVSeriesView(ctx Context) *Favorite {
// 	fav := ctx.Favorite()
// 	return &Favorite{Shows: fav.Shows(ctx)}
// }

func FavoriteTracksView(ctx Context) *FavoriteTracks {
	fav := ctx.Favorite()
	return &FavoriteTracks{Tracks: fav.Tracks(ctx)}
}

// RadioScheduleView is what's on each live station between start and end, in
// lineup order, or only on the station with ID only when it isn't 0.
// Stations with nothing in the range are left out.
func RadioScheduleView(ctx Context, now, start, end time.Time, only uint) *RadioSchedule {
	view := &RadioSchedule{Time: now.UnixMilli(), Start: start.UTC(), End: end.UTC()}
	view.Stations = []RadioStation{}
	r := ctx.Radio()
	if r == nil || !start.Before(end) {
		return view
	}
	m := ctx.Music()
	lib := radio.NewLibrary(m)
	// a schedule about to run out is extended if the job is late
	if err := r.ExtendDue(now, lib); err != nil {
		log.Println(err)
	}
	byStation := make(map[string][]model.RadioTrack)
	for _, t := range r.Schedule(start, end) {
		byStation[t.Station] = append(byStation[t.Station], t)
	}
	tracks := make(map[string]model.Track)
	for _, s := range r.Live() {
		list := byStation[s.Name]
		if len(list) == 0 || (only != 0 && s.ID != only) {
			continue
		}
		station := RadioStation{ID: s.ID, Name: s.Name, Image: s.Image, Tracks: []RadioTrack{}}
		for _, rt := range list {
			t, ok := tracks[rt.RID]
			if !ok {
				var err error
				t, err = m.LookupRID(rt.RID)
				if err != nil {
					// left the library: skip it, the gap is short
					continue
				}
				tracks[rt.RID] = t
			}
			station.Tracks = append(station.Tracks, RadioTrack{
				Start:      rt.Start.UTC(),
				End:        rt.End.UTC(),
				Title:      t.Title,
				Artist:     t.PreferredArtist(),
				Release:    t.ReleaseTitle,
				Image:      ctx.TrackImage(t),
				Background: ctx.TrackBackground(t),
				Location:   ctx.LocateTrack(t),
				ETag:       t.ETag,
				Size:       t.Size,
				ID:         t.ID,
				Show:       rt.Show,
			})
			if rt.Show != "" && !slices.ContainsFunc(station.Shows,
				func(s RadioShow) bool { return s.Name == rt.Show }) {
				show := RadioShow{Name: rt.Show}
				if c, ok := r.Show(s.Name, rt.Show); ok {
					show.Image, show.Description = c.Image, c.Description
				}
				station.Shows = append(station.Shows, show)
			}
		}
		view.Stations = append(view.Stations, station)
	}
	return view
}

// RadioShowsView is when shows air on live station s between start and end,
// from its schedule (so a show that's skipped for too little music isn't
// listed), with each show's image and description from the config.
func RadioShowsView(ctx Context, now, start, end time.Time, s model.Station) *RadioShows {
	view := &RadioShows{Time: now.UnixMilli(), Start: start.UTC(), End: end.UTC(),
		ID: s.ID, Name: s.Name, Shows: []RadioShowSlot{}}
	r := ctx.Radio()
	if r == nil || !start.Before(end) {
		return view
	}
	if err := r.ExtendDue(now, radio.NewLibrary(ctx.Music())); err != nil {
		log.Println(err)
	}
	for _, slot := range r.StationShows(s.Name, start, end) {
		show := RadioShowSlot{Name: slot.Show, Start: slot.Start, End: slot.End}
		if c, ok := r.Show(s.Name, slot.Show); ok {
			show.Image, show.Description = c.Image, c.Description
		}
		view.Shows = append(view.Shows, show)
	}
	return view
}

// GuideView is what's on each channel between start and end.
func GuideView(ctx Context, now, start, end time.Time) *Guide {
	view := &Guide{Time: now.UnixMilli(), Start: start.UTC(), End: end.UTC()}
	view.Channels = []Channel{}
	g := ctx.Guide()
	if g == nil || !start.Before(end) {
		return view
	}
	lib := guide.NewLibrary(ctx.Film(), ctx.TV(), ctx.Music())
	// a feature slot about to air gets its programs now if the job is late
	if err := g.FillDue(now, lib); err != nil {
		log.Println(err)
	}
	for _, l := range g.Listings(start, end, lib) {
		channel := Channel{Name: l.Channel.Name}
		for _, e := range l.Programs {
			channel.Programs = append(channel.Programs, guideProgram(ctx, e))
		}
		view.Channels = append(view.Channels, channel)
	}
	return view
}

func guideProgram(ctx Context, e guide.Entry) Program {
	p := Program{
		Kind:    e.Kind,
		Block:   e.Block,
		Start:   e.Start.UTC(),
		End:     e.End.UTC(),
		TMID:    e.TMID,
		TVID:    e.TVID,
		Season:  e.Season,
		Episode: e.Episode,
	}
	switch {
	case e.Movie != nil:
		m := *e.Movie
		p.TargetID = m.ID
		p.Title = m.Title
		p.Subtitle = m.Tagline
		p.Rating = m.Rating
		p.Image = ctx.MovieImage(m)
		p.Background = ctx.MovieBackground(m)
		p.ETag = m.ETag
		p.Size = m.Size
		p.Location = ctx.LocateMovie(m)
	case e.TVEpisode != nil:
		ep := *e.TVEpisode
		p.TargetID = ep.ID
		p.Title = e.Series.Name
		p.Subtitle = ep.Name
		p.Rating = e.Series.Rating
		p.Image = ctx.TVEpisodeImage(ep)
		p.Background = ctx.TVEpisodeBackground(ep)
		p.ETag = ep.ETag
		p.Size = ep.Size
		p.Location = ctx.LocateTVEpisode(ep)
	case e.Track != nil:
		t := *e.Track
		p.TargetID = t.ID
		p.Title = t.Title
		p.Subtitle = t.PreferredArtist()
		p.Image = ctx.TrackImage(t)
		p.ETag = t.ETag
		p.Size = t.Size
		p.Location = ctx.LocateTrack(t)
	case e.Kind == model.ProgramReserved:
		// a feature whose programs aren't chosen yet
		p.Title = e.Block
		p.Subtitle = e.Description
	default:
		// left the library; show a slate until the next program
		p.Kind = ProgramOffAir
		p.Title = "Off Air"
	}
	return p
}
