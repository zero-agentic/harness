// Package usage counts the tokens the requests to models use, by day,
// provider and model, on this device only.
package usage

import (
	"cmp"
	"encoding/json"
	"errors"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/zero-agentic/harness/ai"
)

// Row is what one model of one provider used on one day, as the
// provider reported it.
type Row struct {
	Day      string `json:"day"`     // the day in local time, 2006-01-02
	Provider string `json:"service"` // the provider's id
	// Host is the address's host for a provider without an address of
	// its own, so that two addresses typed by hand stay apart.
	Host       string `json:"host,omitempty"`
	Model      string `json:"model"`
	Requests   int    `json:"requests"`
	Input      int64  `json:"input"`
	Output     int64  `json:"output"`
	CacheRead  int64  `json:"cache_read,omitempty"`
	CacheWrite int64  `json:"cache_write,omitempty"`
	// Cost is in US dollars, for the requests whose prices were known;
	// Unpriced counts the tokens of the others.
	Cost     float64 `json:"cost,omitempty"`
	Unpriced int64   `json:"unpriced,omitempty"`
}

// Tokens is every token the row counts, sent and received.
func (r Row) Tokens() int64 { return r.Input + r.Output + r.CacheRead + r.CacheWrite }

// Priced reports whether Cost covers all of the row's tokens.
func (r Row) Priced() bool { return r.Unpriced == 0 }

// TokensPerDollar is what an unpriced model's tokens count as against a
// budget in US dollars.
const TokensPerDollar = 1_000_000

// KeepDays is how many days Log keeps.
const KeepDays = 180

// Log counts usage in a small JSON file. A nil *Log counts nothing.
type Log struct {
	path   string
	models *ai.Models

	mu     sync.Mutex
	rows   []Row
	loaded bool
}

// Open counts usage in the file at path; empty keeps it in memory.
// The file is read when first needed. The usage of a provider without an
// address of its own in models is kept by the host of its model's.
func Open(path string, models *ai.Models) *Log {
	return &Log{path: path, models: models}
}

type file struct {
	Version int   `json:"version"`
	Rows    []Row `json:"rows"`
}

// Add counts the usage of a request to the model m at t, which is the
// time of its price too. A request that used nothing is not counted.
func (l *Log) Add(t time.Time, m ai.Model, us ai.Usage) {
	if l == nil || us == (ai.Usage{}) {
		return
	}
	row := Row{Day: t.Local().Format(time.DateOnly), Provider: m.Provider, Model: m.ID}
	if p, ok := l.models.GetProvider(m.Provider); !ok || p.BaseURL() == "" {
		row.Host = host(m.BaseURL)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.load()
	i := slices.IndexFunc(l.rows, func(r Row) bool {
		return r.Day == row.Day && r.Provider == row.Provider && r.Host == row.Host && r.Model == row.Model
	})
	if i < 0 {
		l.rows = append(l.rows, row)
		i = len(l.rows) - 1
	}
	r := &l.rows[i]
	r.Requests++
	r.Input += us.Input
	r.Output += us.Output
	r.CacheRead += us.CacheRead
	r.CacheWrite += us.CacheWrite
	if cost, ok := ai.CalculateCost(m, t, us); ok {
		r.Cost += cost
	} else {
		r.Unpriced += us.Input + us.Output + us.CacheRead + us.CacheWrite
	}
	l.prune(t)
	l.save()
}

// Rows returns the rows of the days from since on (2006-01-02; empty for
// all), the newest day first, and within a day the most used first.
func (l *Log) Rows(since string) []Row {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.load()
	var out []Row
	for _, r := range l.rows {
		if r.Day >= since {
			out = append(out, r)
		}
	}
	slices.SortStableFunc(out, func(a, b Row) int {
		if c := cmp.Compare(b.Day, a.Day); c != 0 {
			return c
		}
		return cmp.Compare(b.Tokens(), a.Tokens())
	})
	return out
}

// Clear forgets all usage.
func (l *Log) Clear() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.rows, l.loaded = nil, true
	if l.path == "" {
		return nil
	}
	if err := os.Remove(l.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func (l *Log) load() {
	if l.loaded {
		return
	}
	l.loaded = true
	if l.path == "" {
		return
	}
	data, err := os.ReadFile(l.path)
	if err != nil {
		return
	}
	var f file
	if json.Unmarshal(data, &f) == nil {
		l.rows = f.Rows
	}
}

// prune drops the days before the last KeepDays.
func (l *Log) prune(now time.Time) {
	first := now.Local().AddDate(0, 0, -KeepDays+1).Format(time.DateOnly)
	l.rows = slices.DeleteFunc(l.rows, func(r Row) bool { return r.Day < first })
}

// save writes the file; a failure only costs the count, never the task.
func (l *Log) save() {
	if l.path == "" {
		return
	}
	data, err := json.Marshal(file{Version: 1, Rows: l.rows})
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(l.path), 0o700)
	tmp := l.path + ".tmp"
	if os.WriteFile(tmp, data, 0o600) == nil {
		_ = os.Rename(tmp, l.path)
	}
}

// Total is what rows add up to.
type Total struct {
	Tokens   int64
	Cost     float64 // US dollars, of the priced tokens
	Unpriced int64   // tokens whose prices were not known
	Requests int
}

// host is the host of an address.
func host(base string) string {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return ""
	}
	return strings.ToLower(u.Host)
}

// Sum is the total of rows.
func Sum(rows []Row) Total {
	var t Total
	for _, r := range rows {
		t.Tokens += r.Tokens()
		t.Cost += r.Cost
		t.Unpriced += r.Unpriced
		t.Requests += r.Requests
	}
	return t
}
