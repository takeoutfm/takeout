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

package client

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const testInterval = 50 * time.Millisecond

// rateLimitAll calls RateLimit for each host at the same time and returns
// when each call returned, by host.
func rateLimitAll(l RateLimiter, hosts []string) map[string][]time.Time {
	var mu sync.Mutex
	var wg sync.WaitGroup
	starts := make(map[string][]time.Time)
	for _, host := range hosts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			l.RateLimit(host)
			mu.Lock()
			starts[host] = append(starts[host], time.Now())
			mu.Unlock()
		}()
	}
	wg.Wait()
	for _, s := range starts {
		slices.SortFunc(s, func(a, b time.Time) int { return a.Compare(b) })
	}
	return starts
}

func TestLimiterConcurrent(t *testing.T) {
	l := newTimeLimiter(testInterval)
	begin := time.Now()
	starts := rateLimitAll(l, []string{"a", "a", "a", "a", "a"})["a"]
	if len(starts) != 5 {
		t.Fatalf("expected 5 starts, got %d", len(starts))
	}
	// allow a little early wakeup from the timer
	slack := testInterval / 10
	for i := 1; i < len(starts); i++ {
		if gap := starts[i].Sub(starts[i-1]); gap < testInterval-slack {
			t.Errorf("start %d only %s after the one before", i, gap)
		}
	}
	if total := starts[4].Sub(begin); total < 4*testInterval-slack {
		t.Errorf("expected 5 requests to take at least %s, took %s", 4*testInterval, total)
	}
}

func TestLimiterFirstRequestImmediate(t *testing.T) {
	l := newTimeLimiter(time.Hour)
	begin := time.Now()
	l.RateLimit("a")
	if d := time.Since(begin); d > testInterval {
		t.Errorf("first request waited %s", d)
	}
}

func TestLimiterHostsIndependent(t *testing.T) {
	l := newTimeLimiter(time.Hour)
	begin := time.Now()
	rateLimitAll(l, []string{"a", "b", "c"})
	if d := time.Since(begin); d > testInterval {
		t.Errorf("different hosts waited on each other for %s", d)
	}
}

func TestLimiterIdle(t *testing.T) {
	l := newTimeLimiter(testInterval)
	l.RateLimit("a")
	time.Sleep(2 * testInterval)
	begin := time.Now()
	l.RateLimit("a")
	if d := time.Since(begin); d > testInterval/2 {
		t.Errorf("request after an idle interval waited %s", d)
	}
}

func TestLimiterDailyLimit(t *testing.T) {
	l := newTimeLimiter(0)
	now := time.Date(2026, 12, 2, 10, 30, 0, 0, time.UTC)
	l.clock = func() time.Time { return now }
	l.setDailyLimit("capped", 3)
	for i := range 3 {
		if err := l.RateLimit("capped"); err != nil {
			t.Fatalf("request %d: %v", i+1, err)
		}
	}
	if err := l.RateLimit("capped"); !errors.Is(err, ErrDailyLimit) {
		t.Fatalf("expected ErrDailyLimit, got %v", err)
	}
	// refused requests aren't counted, and other hosts aren't limited
	for range 10 {
		if err := l.RateLimit("other"); err != nil {
			t.Fatal(err)
		}
	}
	counts := l.dailyCounts()
	if counts["capped"] != 3 || counts["other"] != 10 {
		t.Errorf("unexpected counts %v", counts)
	}

	// still limited 23 hours later
	now = now.Add(23 * time.Hour)
	if err := l.RateLimit("capped"); !errors.Is(err, ErrDailyLimit) {
		t.Fatalf("expected ErrDailyLimit after 23h, got %v", err)
	}
	// a day after the hour they were made, they no longer count
	now = now.Add(time.Hour)
	if err := l.RateLimit("capped"); err != nil {
		t.Fatalf("expected a request after 24h, got %v", err)
	}
	if n := l.dailyCounts()["capped"]; n != 1 {
		t.Errorf("expected 1 request in the last day, got %d", n)
	}

	// removing the limit
	l.setDailyLimit("capped", 0)
	for range 5 {
		if err := l.RateLimit("capped"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestHourCountsRolling(t *testing.T) {
	var c hourCounts
	for h := int64(1000); h < 1030; h++ {
		c.add(h)
		c.add(h)
	}
	// 2 an hour, and only the last 24 hours count
	if n := c.total(1029); n != 48 {
		t.Errorf("expected 48, got %d", n)
	}
	if n := c.total(1029 + 12); n != 24 {
		t.Errorf("expected 24 twelve hours later, got %d", n)
	}
	if n := c.total(1029 + 24); n != 0 {
		t.Errorf("expected 0 a day later, got %d", n)
	}
}

// a getter at its daily limit returns ErrDailyLimit without a request and
// without retrying
func TestGetterDailyLimit(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	l := newTimeLimiter(0)
	l.setDailyLimit("127.0.0.1", 1)
	g := &client{client: srv.Client(), userAgent: "test", rateLimiter: l}
	var result map[string]any
	if err := g.GetJson(srv.URL+"/a", &result); err != nil {
		t.Fatal(err)
	}
	if err := g.GetJson(srv.URL+"/b", &result); !errors.Is(err, ErrDailyLimit) {
		t.Fatalf("expected ErrDailyLimit, got %v", err)
	}
	if n := requests.Load(); n != 1 {
		t.Errorf("expected 1 request, got %d", n)
	}
}
