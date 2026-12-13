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
	"testing"
	"time"

	"takeoutfm.dev/takeout/model"
)

func TestCompilationName(t *testing.T) {
	for _, c := range []struct{ name, want string }{
		{"Tyr", "tyr"},
		{"TYR (2024 Tony Iommi remix)", "tyr"},
		{"Long Road Out of Eden (CD1)", "longroadoutofeden"},
		{"Long Road Out of Eden CD 2", "longroadoutofeden"},
		{"The Beatles (2)", "beatles"},
		{"Help! [Disc 1]", "help"},
		{"Technical Ecstasy", "technicalecstasy"},
		{"Café Bleu", "cafebleu"},
		{"Hell Freezes Over", "hellfreezesover"},
	} {
		if got := compilationName(c.name); got != c.want {
			t.Errorf("compilationName(%q) = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestCompilationNote(t *testing.T) {
	for name, want := range map[string]string{
		"Cross Purposes (2024 remaster)":          "2024remaster",
		"Forbidden (2024 Tony Iommi remix)":       "2024tonyiommiremix",
		"Aluminum Tunes (Disk 1) (Switched On 3)": "switchedon3",
		"Long Road Out of Eden (CD 1)":            "",
		"Eagles":                                  "",
	} {
		if got := compilationNote(name); got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
}

func TestOneEditApart(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"technicalecstasy", "technicalecstacy", true},
		{"millenniumconcert", "milleniumconcert", true},
		{"monomasters", "moremasters", false},
		{"abc", "abc", true},
		{"abc", "abcd", true},
		{"abc", "abde", false},
	} {
		if got := oneEditApart(c.a, c.b); got != c.want {
			t.Errorf("oneEditApart(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

// compilationLibrary stores releases and their discs for the compilation tests.
type compilationLibrary struct {
	t *testing.T
	m *Music
}

func (l compilationLibrary) release(r model.Release, discs ...int) model.Release {
	return l.namedRelease(r, nil, discs...)
}

func (l compilationLibrary) namedRelease(r model.Release, names []string, discs ...int) model.Release {
	if r.Status == "" {
		r.Status = "Official"
	}
	if r.Type == "" {
		r.Type = "Album"
	}
	r.DiscCount = len(discs)
	for i, n := range discs {
		r.TrackCount += n
		md := model.Media{REID: r.REID, Position: i + 1, TrackCount: n}
		if i < len(names) {
			md.Name = names[i]
		}
		if err := l.m.createMedia(&md); err != nil {
			l.t.Fatal(err)
		}
	}
	if err := l.m.createRelease(&r); err != nil {
		l.t.Fatal(err)
	}
	return r
}

// format sets the format of one of a release's discs.
func (l compilationLibrary) format(reid string, position int, format string) {
	err := l.m.db.Model(&model.Media{}).Where("re_id = ? and position = ?", reid, position).
		Update("format", format).Error
	if err != nil {
		l.t.Fatal(err)
	}
}

func year(y int) time.Time {
	return time.Date(y, 1, 1, 0, 0, 0, 0, time.UTC)
}

func TestCompilationAlbums(t *testing.T) {
	m := makeMusic(t)
	l := compilationLibrary{t, m}
	sabbath := model.Artist{Name: "Black Sabbath"}
	eagles := model.Artist{Name: "Eagles"}
	beatles := model.Artist{Name: "The Beatles"}

	// Black Sabbath: two TYRs, the original and a reissue with bonus tracks
	l.release(model.Release{Artist: sabbath.Name, Name: "Headless Cross", GroupName: "Headless Cross", RGID: "rg-hc", REID: "hc", Date: year(1989)}, 8)
	l.release(model.Release{Artist: sabbath.Name, Name: "TYR", GroupName: "TYR", RGID: "rg-tyr", REID: "tyr", Date: year(1990)}, 9)
	l.release(model.Release{Artist: sabbath.Name, Name: "TYR", GroupName: "TYR", RGID: "rg-tyr", REID: "tyr-bonus", Date: year(1990)}, 11)
	l.release(model.Release{Artist: sabbath.Name, Name: "Technical Ecstasy", GroupName: "Technical Ecstasy", RGID: "rg-te", REID: "te", Date: year(1976)}, 8)
	l.release(model.Release{Artist: sabbath.Name, Name: "Mob Rules", GroupName: "Mob Rules", RGID: "rg-mr", REID: "mr", Date: year(1981)}, 9)
	ad := l.namedRelease(model.Release{Artist: sabbath.Name, Name: "Anno Domini: 1989–1995", RGID: "rg-ad", REID: "ad",
		SecondaryType: "Compilation"},
		[]string{"Headless Cross", "Tyr (2024 remaster)", "Technical Ecstacy", "Mob Rule", ""},
		8, 9, 8, 9, 10)

	// Eagles: a studio and a live album both called Eagles, the studio one
	// also as a 2-disc deluxe; a two-disc album
	l.release(model.Release{Artist: eagles.Name, Name: "Eagles", GroupName: "Eagles", RGID: "rg-eagles", REID: "eagles-deluxe", Date: year(1972)}, 10, 10)
	l.release(model.Release{Artist: eagles.Name, Name: "Eagles", GroupName: "Eagles", RGID: "rg-eagles", REID: "eagles", Date: year(1972)}, 10)
	l.release(model.Release{Artist: eagles.Name, Name: "Eagles", GroupName: "Eagles", RGID: "rg-eagles-live", REID: "eagles-live",
		SecondaryType: "Live", Date: year(1996)}, 10)
	l.release(model.Release{Artist: eagles.Name, Name: "Long Road Out of Eden", GroupName: "Long Road Out of Eden", RGID: "rg-lr", REID: "lr", Date: year(2007)}, 11, 9)
	l.release(model.Release{Artist: eagles.Name, Name: "Hell Freezes Over", GroupName: "Hell Freezes Over", RGID: "rg-hfo", REID: "hfo",
		SecondaryType: "Live", Date: year(1994)}, 15)
	legacy := l.namedRelease(model.Release{Artist: eagles.Name, Name: "Legacy", RGID: "rg-legacy", REID: "legacy",
		SecondaryType: "Compilation"},
		[]string{"Eagles", "Long Road Out of Eden (CD1)", "Long Road Out of Eden (CD2)", "Hell Freezes Over", "Singles and B-Sides"},
		10, 11, 9, 9, 20)

	// The Beatles: mono and stereo on one disc; a bootleg-only near name
	l.release(model.Release{Artist: beatles.Name, Name: "Help!", GroupName: "Help!", RGID: "rg-help", REID: "help",
		SecondaryType: "Soundtrack", Date: year(1965)}, 14)
	l.release(model.Release{Artist: beatles.Name, Name: "More Masters", GroupName: "More Masters", RGID: "rg-more", REID: "more",
		Status: "Bootleg"}, 30)
	mono := l.namedRelease(model.Release{Artist: beatles.Name, Name: "The Beatles in Mono", RGID: "rg-mono", REID: "mono",
		SecondaryType: "Compilation"},
		[]string{"Help!", "Mono Masters"},
		28, 30)

	// Rush: a 5.1 DVD-Audio disc of the album after its CD
	rush := model.Artist{Name: "Rush"}
	l.release(model.Release{Artist: rush.Name, Name: "Fly by Night", GroupName: "Fly by Night", RGID: "rg-fbn", REID: "fbn", Date: year(1975)}, 8)
	l.release(model.Release{Artist: rush.Name, Name: "Caress of Steel", GroupName: "Caress of Steel", RGID: "rg-cos", REID: "cos", Date: year(1975)}, 5)
	sector := l.namedRelease(model.Release{Artist: rush.Name, Name: "Sector 1", RGID: "rg-sector", REID: "sector",
		SecondaryType: "Compilation"},
		[]string{"Fly by Night", "Fly by Night (5.1 surround sound)", "Caress of Steel"},
		8, 16, 5)
	l.format("sector", 2, "DVD-Audio")

	// Kraftwerk: German group names, English release names
	kraftwerk := model.Artist{Name: "Kraftwerk"}
	l.release(model.Release{Artist: kraftwerk.Name, Name: "Die Mensch·Maschine", GroupName: "Die Mensch·Maschine", RGID: "rg-mm", REID: "mm-de", Date: year(1978)}, 6)
	l.release(model.Release{Artist: kraftwerk.Name, Name: "The Man·Machine", GroupName: "Die Mensch·Maschine", RGID: "rg-mm", REID: "mm-en", Date: year(1978)}, 6)
	l.release(model.Release{Artist: kraftwerk.Name, Name: "Radio-Aktivität", GroupName: "Radio‐Aktivität", RGID: "rg-ra", REID: "ra-de", Date: year(1975)}, 12)
	l.release(model.Release{Artist: kraftwerk.Name, Name: "Radio-Activity", GroupName: "Radio‐Aktivität", RGID: "rg-ra", REID: "ra-en", Date: year(1975)}, 12)
	catalogue := l.namedRelease(model.Release{Artist: kraftwerk.Name, Name: "The Catalogue", RGID: "rg-catalogue", REID: "catalogue",
		SecondaryType: "Compilation"},
		[]string{"Radio-Activity", "The Man Machine"},
		12, 6)

	// Rush: an EP on a disc of its own
	l.release(model.Release{Artist: rush.Name, Name: "Feedback", GroupName: "Feedback", RGID: "rg-feedback", REID: "feedback",
		Type: "EP", Date: year(2004)}, 8)
	studio := l.namedRelease(model.Release{Artist: rush.Name, Name: "The Studio Albums 1989-2007", RGID: "rg-studio", REID: "studio",
		SecondaryType: "Compilation"},
		[]string{"Vapor Trails", "Feedback"},
		13, 8)

	// Queen: compilation albums packaged together
	queen := model.Artist{Name: "Queen"}
	l.release(model.Release{Artist: queen.Name, Name: "Greatest Hits", GroupName: "Greatest Hits", RGID: "rg-gh1", REID: "gh1",
		SecondaryType: "Compilation", Date: year(1981)}, 17)
	l.release(model.Release{Artist: queen.Name, Name: "Greatest Hits II", GroupName: "Greatest Hits II", RGID: "rg-gh2", REID: "gh2",
		SecondaryType: "Compilation", Date: year(1991)}, 17)
	platinum := l.namedRelease(model.Release{Artist: queen.Name, Name: "The Platinum Collection", RGID: "rg-platinum", REID: "platinum",
		SecondaryType: "Compilation"},
		[]string{"Greatest Hits", "Greatest Hits II"},
		17, 17)

	// a 2024 remaster's bonus track: the only other 9-track releases are a
	// picture disc and a remastered CD
	formats := model.Artist{Name: "Format Sabbath"}
	l.release(model.Release{Artist: formats.Name, Name: "Headless Cross", GroupName: "Headless Cross", RGID: "rg-fmt-hc", REID: "fmt-hc",
		Country: "GB", Artwork: true, FrontArtwork: true, Date: year(1989)}, 8)
	l.release(model.Release{Artist: formats.Name, Name: "Headless Cross", GroupName: "Headless Cross", RGID: "rg-fmt-hc", REID: "fmt-hc-picture",
		Country: "GB", Artwork: true, FrontArtwork: true, Date: year(1989)}, 9)
	l.format("fmt-hc-picture", 1, "12\" Vinyl")
	l.release(model.Release{Artist: formats.Name, Name: "Headless Cross", GroupName: "Headless Cross", RGID: "rg-fmt-hc", REID: "fmt-hc-remaster",
		Country: "CA", Disambiguation: "remastered", Artwork: true, FrontArtwork: true, Date: year(1989)}, 9)
	l.format("fmt-hc-remaster", 1, "CD")
	remastered := l.namedRelease(model.Release{Artist: formats.Name, Name: "Anno Domini", RGID: "rg-fmt-ad", REID: "fmt-ad",
		SecondaryType: "Compilation"},
		[]string{"Headless Cross (2024 remaster)", "Other"},
		9, 9)

	// the disc's note picks the 2024 remaster over the 1994 Japanese CD,
	// which has the same bonus track
	notes := model.Artist{Name: "Note Sabbath"}
	l.release(model.Release{Artist: notes.Name, Name: "Cross Purposes", GroupName: "Cross Purposes", RGID: "rg-note-cp", REID: "note-cp-jp",
		Status: "Official", Country: "JP", Artwork: true, FrontArtwork: true, Date: year(1994)}, 11)
	l.release(model.Release{Artist: notes.Name, Name: "Cross Purposes", GroupName: "Cross Purposes", RGID: "rg-note-cp", REID: "note-cp-2024",
		Status: "Official", Disambiguation: "2024 remaster", Artwork: true, FrontArtwork: true, Date: year(1994)}, 11)
	l.format("note-cp-jp", 1, "CD")
	l.format("note-cp-2024", 1, "Digital Media")
	noted := l.namedRelease(model.Release{Artist: notes.Name, Name: "Anno Domini", RGID: "rg-note-ad", REID: "note-ad",
		SecondaryType: "Compilation"},
		[]string{"Cross Purposes (2024 remaster)", "Other"},
		11, 9)

	// Dio: a The Last In Line release filed under Holy Diver
	dio := model.Artist{Name: "Dio"}
	l.release(model.Release{Artist: dio.Name, Name: "Holy Diver", GroupName: "Holy Diver", RGID: "rg-hd", REID: "hd", Date: year(1983)}, 9)
	l.release(model.Release{Artist: dio.Name, Name: "The Last In Line", GroupName: "Holy Diver", RGID: "rg-hd", REID: "hd-misfiled", Date: year(1983)}, 9)
	l.release(model.Release{Artist: dio.Name, Name: "The Last in Line", GroupName: "The Last in Line", RGID: "rg-lil", REID: "lil", Date: year(1984)}, 9)
	classic := l.namedRelease(model.Release{Artist: dio.Name, Name: "5 Classic Albums", RGID: "rg-classic", REID: "classic",
		SecondaryType: "Compilation"},
		[]string{"Holy Diver", "The Last in Line"},
		9, 9)

	for _, c := range []struct {
		artist model.Artist
		comp   model.Release
		want   []model.CompilationAlbum
	}{
		// Mob Rule: one letter off, but too short for that; disc 5 has no name
		{sabbath, ad, []model.CompilationAlbum{
			{REID: "ad", Disc: 1, DiscCount: 1, AlbumREID: "hc"},
			{REID: "ad", Disc: 2, DiscCount: 1, AlbumREID: "tyr"},
			{REID: "ad", Disc: 3, DiscCount: 1, AlbumREID: "te"},
		}},
		// the studio Eagles, not its deluxe; Hell Freezes Over is 9 tracks, not 15
		{eagles, legacy, []model.CompilationAlbum{
			{REID: "legacy", Disc: 1, DiscCount: 1, AlbumREID: "eagles"},
			{REID: "legacy", Disc: 2, DiscCount: 2, AlbumREID: "lr"},
		}},
		// More Masters is only a bootleg
		{beatles, mono, []model.CompilationAlbum{
			{REID: "mono", Disc: 1, DiscCount: 1, AlbumREID: "help"},
		}},
		// the DVD-Audio disc is left out, so Fly by Night is its CD alone
		{rush, sector, []model.CompilationAlbum{
			{REID: "sector", Disc: 1, DiscCount: 1, AlbumREID: "fbn"},
			{REID: "sector", Disc: 3, DiscCount: 1, AlbumREID: "cos"},
		}},
		// an EP; Vapor Trails isn't stored, so stays
		{rush, studio, []model.CompilationAlbum{
			{REID: "studio", Disc: 2, DiscCount: 1, AlbumREID: "feedback"},
		}},
		// compilation albums are albums too
		{queen, platinum, []model.CompilationAlbum{
			{REID: "platinum", Disc: 1, DiscCount: 1, AlbumREID: "gh1"},
			{REID: "platinum", Disc: 2, DiscCount: 1, AlbumREID: "gh2"},
		}},
		// the release named by the disc's note
		{notes, noted, []model.CompilationAlbum{
			{REID: "note-ad", Disc: 1, DiscCount: 1, AlbumREID: "note-cp-2024"},
		}},
		// a CD before a picture disc
		{formats, remastered, []model.CompilationAlbum{
			{REID: "fmt-ad", Disc: 1, DiscCount: 1, AlbumREID: "fmt-hc-remaster"},
		}},
		// the group's own name before a misfiled release's
		{dio, classic, []model.CompilationAlbum{
			{REID: "classic", Disc: 1, DiscCount: 1, AlbumREID: "hd"},
			{REID: "classic", Disc: 2, DiscCount: 1, AlbumREID: "lil"},
		}},
		// matched by release name, and the release with the disc's name
		{kraftwerk, catalogue, []model.CompilationAlbum{
			{REID: "catalogue", Disc: 1, DiscCount: 1, AlbumREID: "ra-en"},
			{REID: "catalogue", Disc: 2, DiscCount: 1, AlbumREID: "mm-en"},
		}},
	} {
		got := m.compilationAlbumsFor(c.artist, c.comp)
		if len(got) != len(c.want) {
			t.Errorf("%s: got %d albums, want %d: %+v", c.comp.Name, len(got), len(c.want), got)
			continue
		}
		for i := range got {
			g, w := got[i], c.want[i]
			if g.REID != w.REID || g.Disc != w.Disc || g.DiscCount != w.DiscCount || g.AlbumREID != w.AlbumREID {
				t.Errorf("%s album %d: got %+v, want %+v", c.comp.Name, i, g, w)
			}
		}
	}
}

func TestSyncCompilations(t *testing.T) {
	m := makeMusic(t)
	l := compilationLibrary{t, m} // the tests share one database: ids of its own
	sabbath := model.Artist{Name: "Sync Sabbath"}
	l.release(model.Release{Artist: sabbath.Name, Name: "TYR", GroupName: "TYR", RGID: "rg-sync-tyr", REID: "sync-tyr", Date: year(1990)}, 9)
	ad := l.namedRelease(model.Release{Artist: sabbath.Name, Name: "Anno Domini: 1989–1995", RGID: "rg-sync-ad", REID: "sync-ad",
		SecondaryType: "Compilation"},
		[]string{"Headless Cross", "Tyr"},
		8, 9)
	// not owned: no tracks, so not checked
	l.namedRelease(model.Release{Artist: sabbath.Name, Name: "The Rules of Hell", RGID: "rg-sync-roh", REID: "sync-roh",
		SecondaryType: "Compilation"},
		[]string{"Tyr", "Other"},
		9, 9)
	track := model.Track{Artist: sabbath.Name, Release: ad.Name, REID: ad.REID, Key: "sync-ad/2-01"}
	if err := m.db.Create(&track).Error; err != nil {
		t.Fatal(err)
	}

	// twice: the rows are replaced, not added to
	for range 2 {
		if err := m.syncCompilationsFor([]model.Artist{sabbath}); err != nil {
			t.Fatal(err)
		}
	}
	albums := m.CompilationAlbums(ad)
	if len(albums) != 1 || albums[0].Disc != 2 || albums[0].AlbumREID != "sync-tyr" {
		t.Fatalf("albums %+v", albums)
	}
	var count int64
	m.db.Model(&model.CompilationAlbum{}).Where("re_id = ?", ad.REID).Count(&count)
	if count != 1 {
		t.Errorf("got %d rows, want 1", count)
	}

	// the matched album joins the artwork check and the covers
	found := false
	for _, r := range m.releasesWithoutArtwork() {
		found = found || r.REID == "sync-tyr"
	}
	if !found {
		t.Error("sync-tyr not in releasesWithoutArtwork")
	}
	if r := m.artistCompilationAlbumReleases(sabbath); len(r) != 1 || r[0].REID != "sync-tyr" {
		t.Errorf("artistCompilationAlbumReleases %+v", r)
	}

	// no longer owned: its rows go
	m.db.Unscoped().Delete(&track)
	if err := m.syncCompilationsFor(nil); err != nil {
		t.Fatal(err)
	}
	if albums := m.CompilationAlbums(ad); len(albums) != 0 {
		t.Errorf("albums after removal %+v", albums)
	}
}

func TestCompilationAlbumReleases(t *testing.T) {
	m := makeMusic(t)
	l := compilationLibrary{t, m} // the tests share one database: ids of its own
	artist := "View Sabbath"
	l.release(model.Release{Artist: artist, Name: "TYR", GroupName: "TYR", RGID: "rg-view-tyr", REID: "view-tyr"}, 9)
	l.release(model.Release{Artist: artist, Name: "Forbidden", GroupName: "Forbidden", RGID: "rg-view-forbidden", REID: "view-forbidden"}, 10)
	c := l.namedRelease(model.Release{Artist: artist, Name: "Anno Domini", RGID: "rg-view-ad", REID: "view-ad",
		SecondaryType: "Compilation"}, []string{"Tyr", "Forbidden"}, 9, 10)
	for _, a := range []model.CompilationAlbum{
		{REID: c.REID, Disc: 1, DiscCount: 1, AlbumREID: "view-tyr"},
		{REID: c.REID, Disc: 2, DiscCount: 1, AlbumREID: "view-forbidden"},
	} {
		if err := m.createCompilationAlbum(&a); err != nil {
			t.Fatal(err)
		}
	}

	releases := m.CompilationAlbumReleases(c)
	if len(releases) != 2 || releases["view-tyr"].Name != "TYR" || releases["view-forbidden"].Name != "Forbidden" {
		t.Fatalf("releases %+v", releases)
	}
}
