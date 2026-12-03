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

// Package client provides an http client used extensively by Takeout for
// syncing media. There's support for local file-based caching and cache-only
// usage.
package client // import "takeoutfm.dev/takeout/lib/client"

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gregjones/httpcache"
	"github.com/gregjones/httpcache/diskcache"
	"takeoutfm.dev/takeout/lib/header"
	"takeoutfm.dev/takeout/lib/log"
	"takeoutfm.dev/takeout/lib/pls"
)

const (
	DirectiveMaxAge       = "max-age"
	DirectiveOnlyIfCached = "only-if-cached"
)

var (
	ErrCacheMiss          = errors.New("cache miss")
	ErrSchemeNotSupported = errors.New("scheme not supported")
	// ErrDailyLimit is returned without making a request when a host has
	// had its daily limit of requests in the last 24 hours.
	ErrDailyLimit = errors.New("daily request limit reached")
)

// StatusError is returned for a response that isn't 200 OK, so callers can
// tell a 404 apart from other failures with errors.As.
type StatusError struct {
	Code int
	URL  string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("http error %d: %s", e.Code, e.URL)
}

// RateLimiter waits until a request to host may be made. It returns an
// error, such as ErrDailyLimit, when the request must not be made.
type RateLimiter interface {
	RateLimit(host string) error
}

type Config struct {
	UserAgent string
	CacheDir  string
	MaxAge    time.Duration
}

func (c *Config) Merge(o Config) {
	if o.CacheDir != "" {
		c.CacheDir = o.CacheDir
	}
	c.MaxAge = o.MaxAge
	if o.UserAgent != "" {
		c.UserAgent = o.UserAgent
	}
}

type Getter interface {
	Get(url string) (http.Header, []byte, error)
	GetBody(url string) ([]byte, error)
	GetJson(url string, result any) error
	GetJsonWith(headers map[string]string, url string, result any) error
	GetXML(url string, result any) error
	GetPLS(url string) (pls.Playlist, error)
}

type client struct {
	client      *http.Client
	useCache    bool
	userAgent   string
	cache       httpcache.Cache
	maxAge      time.Duration
	onlyCached  bool
	rateLimiter RateLimiter
}

func NewDefaultGetter() Getter {
	c := &client{}
	c.client = &http.Client{}
	c.rateLimiter = DefaultLimiter
	return c
}

func NewCacheOnlyGetter(config Config) Getter {
	c := &client{}
	c.onlyCached = true
	c.useCache = true
	c.userAgent = config.UserAgent
	c.maxAge = config.MaxAge
	c.cache = diskcache.New(config.CacheDir)
	transport := httpcache.NewTransport(c.cache)
	c.client = transport.Client()
	c.rateLimiter = DefaultLimiter
	return c
}

func NewGetter(config Config) Getter {
	c := &client{}
	c.userAgent = config.UserAgent
	c.useCache = len(config.CacheDir) > 0
	if c.useCache {
		c.maxAge = config.MaxAge
		c.cache = diskcache.New(config.CacheDir)
		transport := httpcache.NewTransport(c.cache)
		c.client = transport.Client()
	} else {
		c.client = &http.Client{}
	}
	c.rateLimiter = DefaultLimiter
	return c
}

func NewTransportGetter(config Config, transport http.RoundTripper) Getter {
	c := &client{}
	c.userAgent = config.UserAgent
	c.useCache = false
	c.client = &http.Client{Transport: transport}
	c.rateLimiter = UnlimitedLimiter
	return c
}

// DefaultLimiter allows one request a second to each host, for the whole
// process, however many requests are made at once. It counts requests to
// each host and enforces daily limits set with SetDailyLimit.
var DefaultLimiter RateLimiter = defaultLimiter
var UnlimitedLimiter RateLimiter = unlimitedLimiter(0)

var defaultLimiter = newTimeLimiter(time.Second)

// SetDailyLimit limits DefaultLimiter to limit requests to host in any 24
// hours. A limit of 0 or less removes it. Hosts are unlimited by default.
func SetDailyLimit(host string, limit int) {
	defaultLimiter.setDailyLimit(host, limit)
}

// DailyCounts is the number of requests DefaultLimiter allowed to each host
// in the last 24 hours. Cached responses aren't counted.
func DailyCounts() map[string]int {
	return defaultLimiter.dailyCounts()
}

// timeLimiter spaces the start of requests to each host at least interval
// apart. Each caller reserves the host's next free time and sleeps until
// then, so concurrent callers take turns in the order they arrived. A
// request to a host that hasn't been used for an interval goes right away.
//
// It also counts requests to each host by the hour, for the last 24 hours,
// and refuses requests to a host that has reached its daily limit.
type timeLimiter struct {
	interval time.Duration
	clock    func() time.Time // for counting; tests change it
	mu       sync.Mutex
	next     map[string]time.Time // host -> earliest start of its next request
	counts   map[string]*hourCounts
	limits   map[string]int
}

func newTimeLimiter(interval time.Duration) *timeLimiter {
	return &timeLimiter{
		interval: interval,
		clock:    time.Now,
		next:     make(map[string]time.Time),
		counts:   make(map[string]*hourCounts),
		limits:   make(map[string]int),
	}
}

func (l *timeLimiter) RateLimit(host string) error {
	l.mu.Lock()
	hour := l.clock().Unix() / 3600
	counts := l.counts[host]
	if counts == nil {
		counts = &hourCounts{}
		l.counts[host] = counts
	}
	if limit := l.limits[host]; limit > 0 && counts.total(hour) >= limit {
		l.mu.Unlock()
		return fmt.Errorf("%w: %d requests to %s", ErrDailyLimit, limit, host)
	}
	counts.add(hour)

	now := time.Now()
	start := l.next[host]
	if start.Before(now) {
		start = now
	}
	l.next[host] = start.Add(l.interval)
	l.mu.Unlock()
	time.Sleep(time.Until(start))
	return nil
}

func (l *timeLimiter) setDailyLimit(host string, limit int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if limit > 0 {
		l.limits[host] = limit
	} else {
		delete(l.limits, host)
	}
}

func (l *timeLimiter) dailyCounts() map[string]int {
	l.mu.Lock()
	defer l.mu.Unlock()
	hour := l.clock().Unix() / 3600
	result := make(map[string]int)
	for host, counts := range l.counts {
		if n := counts.total(hour); n > 0 {
			result[host] = n
		}
	}
	return result
}

// hourCounts is requests per hour for the last 24 hours. Slot i counts
// hour[i], an hour since the epoch, and is reused when that hour is over a
// day old.
type hourCounts struct {
	count [24]int
	hour  [24]int64
}

func (c *hourCounts) add(hour int64) {
	i := hour % 24
	if c.hour[i] != hour {
		c.hour[i] = hour
		c.count[i] = 0
	}
	c.count[i]++
}

// total is the requests in this hour and the 23 before it.
func (c *hourCounts) total(hour int64) int {
	n := 0
	for i := range c.count {
		if c.hour[i] > hour-24 && c.hour[i] <= hour {
			n += c.count[i]
		}
	}
	return n
}

type unlimitedLimiter int

func (unlimitedLimiter) RateLimit(host string) error {
	return nil
}

func (c *client) doGet(headers map[string]string, urlStr string) (*http.Response, error) {
	//log.Printf("doGet %s\n", urlStr)
	url, err := url.Parse(urlStr)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodGet, url.String(), nil)
	if err != nil {
		return nil, err
	}

	req.Header.Set(header.UserAgent, c.userAgent)
	if headers != nil {
		for k, v := range headers {
			req.Header.Set(k, v)
		}
	}

	throttle := true
	if c.useCache {
		maxAge := int(c.maxAge.Seconds())
		if c.onlyCached {
			req.Header.Set(header.CacheControl, DirectiveOnlyIfCached)
		} else if maxAge > 0 {
			req.Header.Set(header.CacheControl, fmt.Sprintf("%s=%d", DirectiveMaxAge, maxAge))
		}
		// peek into the cache, if there's something there don't slow down
		cachedResp, err := httpcache.CachedResponse(c.cache, req)
		if err != nil {
			log.Printf("cache error %s\n", err)
		}
		if cachedResp != nil {
			throttle = false
			//log.Printf("is cached\n")
		}
	}
	if throttle {
		if err := c.rateLimiter.RateLimit(url.Hostname()); err != nil {
			// not made, so nothing to retry
			return nil, err
		}
	}

	//log.Printf("get %s\n", req.URL.String())
	resp, err := c.client.Do(req)
	if err != nil {
		log.Printf("client.Do err %s\n", err)
		return nil, err
	}

	if c.onlyCached && resp.StatusCode == 504 {
		// the cache returns 504 for cache only miss
		return nil, ErrCacheMiss
	}

	if resp.StatusCode != 200 {
		return resp, &StatusError{Code: resp.StatusCode, URL: url.String()}
	}

	return resp, err
}

const (
	maxAttempts = 5
	backoff     = time.Second * 3
)

func (c *client) doGetWithRetry(headers map[string]string, url string) (*http.Response, error) {
	var resp *http.Response
	var err error

	for attempt := range maxAttempts {
		resp, err = c.doGet(headers, url)
		if err == nil || resp == nil {
			// success
			// or error with no response
			break
		}
		if resp.StatusCode < http.StatusInternalServerError &&
			resp.StatusCode != http.StatusTooManyRequests {
			break
		}
		// server error, try again with backoff
		if attempt+1 < maxAttempts {
			log.Printf("got err %d: retry backoff attempt %d of %d\n",
				resp.StatusCode,
				attempt+1,
				maxAttempts)
			time.Sleep(backoff)
		}
	}

	return resp, err
}

func (c *client) GetWith(headers map[string]string, url string) (http.Header, []byte, error) {
	resp, err := c.doGetWithRetry(headers, url)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	return resp.Header, body, err
}

func (c *client) Get(url string) (http.Header, []byte, error) {
	return c.GetWith(nil, url)
}

func (c *client) GetBody(url string) (body []byte, err error) {
	_, body, err = c.GetWith(nil, url)
	return
}

func (c *client) GetJson(url string, result any) error {
	return c.GetJsonWith(nil, url, result)
}

func (c *client) GetJsonWith(headers map[string]string, url string, result any) error {
	resp, err := c.doGetWithRetry(headers, url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	decoder := json.NewDecoder(resp.Body)
	if err = decoder.Decode(result); err != nil {
		return err
	}
	return nil
}

func (c *client) GetXML(urlString string, result any) error {
	// TODO use only for testing
	// if strings.HasPrefix(urlString, "file:") {
	// 	u, err := url.Parse(urlString)
	// 	if err != nil {
	// 		return err
	// 	}
	// 	data, err := os.ReadFile(u.Path[1:])
	// 	if err != nil {
	// 		return err
	// 	}
	// 	reader := bytes.NewReader(data)
	// 	decoder := xml.NewDecoder(reader)
	// 	if err = decoder.Decode(result); err != nil {
	// 		return err
	// 	}
	// } else {
	resp, err := c.doGet(nil, urlString)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	decoder := xml.NewDecoder(resp.Body)
	if err = decoder.Decode(result); err != nil {
		return err
	}
	return nil
}

func (c *client) GetPLS(urlString string) (pls.Playlist, error) {
	resp, err := c.doGet(nil, urlString)
	if err != nil {
		return pls.Playlist{}, err
	}
	defer resp.Body.Close()
	return pls.Parse(resp.Body)

}

func Get(path string) ([]byte, error) {
	if strings.HasPrefix(path, "http") {
		c := NewDefaultGetter()
		return c.GetBody(path)
	} else if strings.HasPrefix(path, "file") {
		u, err := url.Parse(path)
		if err != nil {
			return nil, err
		}
		return os.ReadFile(u.Path)
	} else {
		return os.ReadFile(path)
	}
	// return nil, ErrSchemeNotSupported
}
