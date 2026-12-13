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
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"takeoutfm.dev/takeout/lib/log"
	. "takeoutfm.dev/takeout/model"
)

// Unpacking a compilation: its discs that are original albums, matched by
// name and exact track count against the artist's stored albums. A disc that
// doesn't match stays part of the compilation, so a miss is safe and a wrong
// match isn't: the rule leans toward missing.

var (
	discMarkerRegexp = regexp.MustCompile(`\s*[(\[]\s*(\d+|cd\s*\d+|disc\s*\d+)\s*[)\]]\s*$`) // (1), [CD 2]
	discSuffixRegexp = regexp.MustCompile(`\s+(cd|disc)\s*\d+\s*$`)                           // CD1, Disc 2
	parenRegexp      = regexp.MustCompile(`\s*[(\[][^)\]]*[)\]]`)                             // (2024 remaster)
)

// compilationName normalizes a disc or album name for matching: no case,
// accents, punctuation, disc markers, parentheses or leading "The".
func compilationName(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	name = discMarkerRegexp.ReplaceAllString(name, "")
	name = discSuffixRegexp.ReplaceAllString(name, "")
	name = parenRegexp.ReplaceAllString(name, "")
	name = normalizeTitle(name)
	name = strings.TrimPrefix(name, "the ")
	return strings.ReplaceAll(name, " ", "")
}

// compilationNote is the note in a disc name's last parentheses, normalized
// like a name: "2024remaster" for "Cross Purposes (2024 remaster)".
func compilationNote(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	name = discMarkerRegexp.ReplaceAllString(name, "")
	notes := parenRegexp.FindAllString(name, -1)
	if len(notes) == 0 {
		return ""
	}
	note := strings.Trim(notes[len(notes)-1], " ()[]")
	return compilationName(note)
}

// oneEditApart reports whether a and b differ by at most one letter added,
// removed or changed.
func oneEditApart(a, b string) bool {
	x, y := []rune(a), []rune(b)
	if len(x) < len(y) {
		x, y = y, x
	}
	if len(x)-len(y) > 1 {
		return false
	}
	i := 0
	for i < len(y) && x[i] == y[i] {
		i++
	}
	if i == len(x) {
		return true // the same
	}
	if len(x) == len(y) {
		return string(x[i+1:]) == string(y[i+1:]) // one changed
	}
	return string(x[i+1:]) == string(y[i:]) // one added
}

// A name allows one letter wrong when it has at least this many letters.
const compilationFuzzyLength = 8

// Discs left out on both sides: video, and an album again in another form
// (5.1 on DVD-Audio) that would join its CD in a run. Sync already leaves out
// DVD-Video and Blu-ray.
var compilationSkipFormats = map[string]bool{
	"DVD":       true,
	"DVD-Audio": true,
	"VHS":       true,
}

// releaseTracks is a release's track count without the skipped discs.
func releaseTracks(r Release) int {
	total := 0
	for _, md := range r.Media {
		if !compilationSkipFormats[md.Format] {
			total += md.TrackCount
		}
	}
	return total
}

// trackCounts is every disc's and every release total's track count.
func trackCounts(releases ...Release) map[int]bool {
	counts := make(map[int]bool)
	for _, r := range releases {
		for _, md := range r.Media {
			if !compilationSkipFormats[md.Format] {
				counts[md.TrackCount] = true
			}
		}
		counts[releaseTracks(r)] = true
	}
	return counts
}

// countsFit reports whether n tracks are a disc or a release of the counts,
// or exactly twice one: mono and stereo on one disc. A release with no media
// counts 0 tracks, which never fits.
func countsFit(counts map[int]bool, n int) bool {
	return n > 0 && (counts[n] || (n%2 == 0 && counts[n/2]))
}

// discRun is consecutive discs of a compilation with the same name: one album,
// such as Long Road Out of Eden (CD1) and (CD2).
type discRun struct {
	disc, count, tracks int
	name                string
	note                string // the first disc's note: 2024remaster
}

func discRuns(media []Media) []discRun {
	sort.Slice(media, func(i, j int) bool { return media[i].Position < media[j].Position })
	var runs []discRun
	for _, md := range media {
		name := compilationName(md.Name)
		if name == "" || compilationSkipFormats[md.Format] {
			continue // no name, or a skipped format: never matched
		}
		if n := len(runs); n > 0 && runs[n-1].name == name &&
			runs[n-1].disc+runs[n-1].count == md.Position {
			runs[n-1].count++
			runs[n-1].tracks += md.TrackCount
			continue
		}
		runs = append(runs, discRun{disc: md.Position, count: 1, tracks: md.TrackCount, name: name,
			note: compilationNote(md.Name)})
	}
	return runs
}

// albumGroup is a candidate album: the stored releases of one release group.
// Besides the group's name, each release has its own, which can be in another
// language: Die Mensch·Maschine is also The Man·Machine.
type albumGroup struct {
	name         string
	releaseNames map[string]bool
	releases     []Release
	counts       map[int]bool
}

// groupNameMatches are the ways a disc's name can match an album, in order:
// the group's own name before its releases' names, since a release can be
// filed under the wrong group (a JP The Last In Line under Holy Diver).
func groupNameMatches(long bool) []func(g *albumGroup, name string) bool {
	matches := []func(g *albumGroup, name string) bool{
		func(g *albumGroup, name string) bool { return g.name == name },
		func(g *albumGroup, name string) bool { return g.releaseNames[name] },
	}
	if long {
		matches = append(matches,
			func(g *albumGroup, name string) bool { return oneEditApart(g.name, name) },
			func(g *albumGroup, name string) bool {
				for n := range g.releaseNames {
					if oneEditApart(n, name) {
						return true
					}
				}
				return false
			})
	}
	return matches
}

// preferGroup orders matching albums: the studio album first, then one with
// a date, then the earliest.
func preferGroup(a, b *albumGroup) bool {
	ra, rb := a.releases[0], b.releases[0]
	if (ra.SecondaryType == "") != (rb.SecondaryType == "") {
		return ra.SecondaryType == ""
	}
	if ra.Date.IsZero() != rb.Date.IsZero() {
		return !ra.Date.IsZero()
	}
	if !ra.Date.Equal(rb.Date) {
		return ra.Date.Before(rb.Date)
	}
	return ra.RGID < rb.RGID
}

// closestReleases are an album's releases whose counts fit the run, narrowed
// to the closest: the whole release before one disc of a bigger edition (the
// 10-track Eagles, not a 20-track deluxe), then one with the disc's own name
// (Radio-Activity, not Radio-Aktivität), then one whose disambiguation is the
// disc's note (the "2024 remaster" release for "Cross Purposes (2024
// remaster)"), then one on a preferred format (CD or digital, not a picture
// disc). sync's pickRelease chooses among them.
func (m *Music) closestReleases(releases []Release, run discRun) []Release {
	releases = narrowReleases(releases, func(r Release) bool {
		return countsFit(trackCounts(r), run.tracks)
	})
	releases = narrowReleases(releases, func(r Release) bool {
		n := releaseTracks(r)
		return n == run.tracks || 2*n == run.tracks
	})
	releases = narrowReleases(releases, func(r Release) bool {
		return compilationName(r.Name) == run.name
	})
	if run.note != "" {
		releases = narrowReleases(releases, func(r Release) bool {
			return compilationName(r.Disambiguation) == run.note
		})
	}
	formats := m.formatMap()
	return narrowReleases(releases, func(r Release) bool {
		if len(r.Media) == 0 {
			return false
		}
		_, ok := formats[r.Media[0].Format]
		return ok
	})
}

// narrowReleases keeps the releases that pass, unless none do.
func narrowReleases(releases []Release, keep func(Release) bool) []Release {
	var kept []Release
	for _, r := range releases {
		if keep(r) {
			kept = append(kept, r)
		}
	}
	if len(kept) == 0 {
		return releases
	}
	return kept
}

// matchCompilation finds the albums among a compilation's discs. Candidates
// are the artist's albums (compilationCandidates) with their Media.
func (m *Music) matchCompilation(c Release, discs []Media, candidates []Release) []CompilationAlbum {
	groups := make(map[string]*albumGroup)
	for _, r := range candidates {
		g, ok := groups[r.RGID]
		if !ok {
			g = &albumGroup{name: compilationName(r.GroupName), releaseNames: make(map[string]bool)}
			groups[r.RGID] = g
		}
		g.releaseNames[compilationName(r.Name)] = true
		g.releases = append(g.releases, r)
	}
	for _, g := range groups {
		g.counts = trackCounts(g.releases...)
	}

	var albums []CompilationAlbum
	for _, run := range discRuns(discs) {
		// names: the first way that matches any album
		var named []*albumGroup
		long := utf8.RuneCountInString(run.name) >= compilationFuzzyLength
		for _, match := range groupNameMatches(long) {
			for _, g := range groups {
				if match(g, run.name) {
					named = append(named, g)
				}
			}
			if len(named) > 0 {
				break
			}
		}
		// track count, exact
		var fit []*albumGroup
		for _, g := range named {
			if countsFit(g.counts, run.tracks) {
				fit = append(fit, g)
			}
		}
		if len(fit) == 0 {
			continue
		}
		sort.Slice(fit, func(i, j int) bool { return preferGroup(fit[i], fit[j]) })
		releases := m.closestReleases(fit[0].releases, run)
		pick := m.pickRelease(releases)
		if pick < 0 {
			continue
		}
		albums = append(albums, CompilationAlbum{
			REID:      c.REID,
			Disc:      run.disc,
			DiscCount: run.count,
			AlbumREID: releases[pick].REID,
		})
	}
	return albums
}

// compilationAlbumsFor finds the albums in one of the artist's compilations
// from the stored releases.
func (m *Music) compilationAlbumsFor(a Artist, c Release) []CompilationAlbum {
	candidates := m.compilationCandidates(a, c.RGID)
	if len(candidates) == 0 {
		return nil
	}
	media := make(map[string][]Media)
	for _, md := range m.compilationCandidateMedia(a, c.RGID) {
		media[md.REID] = append(media[md.REID], md)
	}
	for i := range candidates {
		candidates[i].Media = media[candidates[i].REID]
	}
	return m.matchCompilation(c, m.releaseMedia(c), candidates)
}

func (m *Music) syncCompilations() error {
	return m.syncCompilationsFor(m.Artists())
}

// syncCompilationsFor finds the albums in each artist's owned compilations,
// replacing each compilation's rows, then drops the rows of compilations no
// longer owned.
func (m *Music) syncCompilationsFor(artists []Artist) error {
	for _, a := range artists {
		for _, c := range m.artistCompilations(a) {
			albums := m.compilationAlbumsFor(a, c)
			err := m.deleteCompilationAlbums(c.REID)
			if err != nil {
				return err
			}
			for i := range albums {
				err = m.createCompilationAlbum(&albums[i])
				if err != nil {
					return err
				}
			}
			log.Printf("compilation %s / %s: %d albums\n", a.Name, c.Name, len(albums))
		}
	}
	return m.deleteUnownedCompilationAlbums()
}
