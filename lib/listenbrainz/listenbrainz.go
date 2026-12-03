// Copyright 2024 defsub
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

package listenbrainz // import "takeoutfm.dev/takeout/lib/listenbrainz"

import (
	"strings"

	"takeoutfm.dev/takeout/lib/client"
)

type Config struct {
	Token string
}

type ListenBrainz struct {
	config Config
	client client.Getter
}

func NewListenBrainz(config Config, client client.Getter) *ListenBrainz {
	return &ListenBrainz{
		config: config,
		client: client,
	}
}

type TopTrack struct {
	track string
	rank  int
}

func (t TopTrack) Track() string {
	return t.track
}

func (t TopTrack) Rank() int {
	return t.rank
}

type Result struct {
	// ignore artist_mbids
	// ignore artists
	ArtistName    string `json:"artist_name"`
	Length        int    `json:"length"`
	RID           string `json:"recording_mbid"`
	RecordingName string `json:"recording_name"`
	REID          string `json:"release_mbid"`
	ReleaseName   string `json:"release_name"`
	ListenCount   int    `json:"total_listen_count"`
	UserCount     int    `json:"user_count"`
}

// ArtistTopTracks returns all top tracks from ListenBrainz.
func (l *ListenBrainz) ArtistTopTracks(arid string) ([]TopTrack, error) {
	var results []Result

	if l.config.Token == "" {
		// not configured so skip
		return make([]TopTrack, 0), nil
	}

	if err := client.DefaultLimiter.RateLimit("listenbrainz.org"); err != nil {
		return nil, err
	}

	// newer listenbrainz requires authhorization header
	//
	// https://listenbrainz.readthedocs.io/en/latest/users/api/index.html#add-the-user-token-to-your-requests
	//
	// # Use the account owner's token for exports and other account-specific operations.
	// TOKEN = 'YOUR_TOKEN_HERE'
	// AUTH_HEADER = {
	//   "Authorization": "Token {0}".format(TOKEN)
	// }
	token := strings.Join([]string{"Token", l.config.Token}, " ")
	headers := map[string]string{
		"Authorization": token,
	}

	url := "https://api.listenbrainz.org/1/popularity/top-recordings-for-artist/" + arid

	err := l.client.GetJsonWith(headers, url, &results)
	if err != nil {
		return nil, err
	}

	var tracks []TopTrack
	for i, track := range results {
		tracks = append(tracks, TopTrack{track: track.RecordingName, rank: i + 1})
	}

	return tracks, nil
}
