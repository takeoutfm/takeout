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
	"time"

	"takeoutfm.dev/takeout/lib/log"
	"takeoutfm.dev/takeout/lib/setlist"
	. "takeoutfm.dev/takeout/model"
)

// The setlist.fm terms allow caching only for short periods, so setlists
// are kept in the database for the same time as the HTTP cache keeps
// setlist.fm responses (Setlist.Client.MaxAge).
const defaultSetlistCacheAge = 24 * time.Hour

func (m *Music) setlistCacheAge() time.Duration {
	if age := m.config.Setlist.Client.MaxAge; age > 0 {
		return age
	}
	return defaultSetlistCacheAge
}

// cachedSetlist returns a setlist saved within the cache age.
func (m *Music) cachedSetlist(id string) (setlist.Setlist, bool) {
	var rows []Setlist
	m.db.Where("sl_id = ? and fetched > ?", id, time.Now().Add(-m.setlistCacheAge())).
		Limit(1).Find(&rows)
	if len(rows) == 0 {
		return setlist.Setlist{}, false
	}
	var s setlist.Setlist
	if err := json.Unmarshal([]byte(rows[0].Data), &s); err != nil {
		return setlist.Setlist{}, false
	}
	return s, true
}

// cacheSetlists saves setlists received from setlist.fm, first deleting
// those past the cache age. A setlist already saved with the same version
// keeps its fetch time so it still expires on time; a new version replaces
// it.
func (m *Music) cacheSetlists(list []setlist.Setlist) {
	if len(list) == 0 {
		return
	}
	now := time.Now()
	m.db.Unscoped().Where("fetched <= ?", now.Add(-m.setlistCacheAge())).Delete(&Setlist{})
	for _, s := range list {
		if s.Id == "" {
			continue
		}
		var rows []Setlist
		m.db.Where("sl_id = ?", s.Id).Limit(1).Find(&rows)
		var row Setlist
		if len(rows) > 0 {
			row = rows[0]
			if row.VersionID == s.VersionId {
				continue
			}
		}
		data, err := json.Marshal(s)
		if err != nil {
			continue
		}
		row.SLID = s.Id
		row.VersionID = s.VersionId
		row.Fetched = now
		row.Data = string(data)
		if err := m.db.Save(&row).Error; err != nil {
			log.Printf("setlist cache %s: %s\n", s.Id, err)
		}
	}
}
