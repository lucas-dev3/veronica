package usage

import "time"

// Totals sums turns. Input is new input plus cache writes; cache reads are
// left out.
type Totals struct {
	Input, Output int
	CostUSD       float64
	Turns         int
}

func (t *Totals) add(r Record) {
	t.Input += r.Input + r.CacheWrite
	t.Output += r.Output
	t.CostUSD += r.CostUSD
	t.Turns++
}

// Bucket is the totals of one day or week, starting at Start.
type Bucket struct {
	Start time.Time
	Totals
}

// date is the calendar date of t in loc, held as midnight UTC so that date
// arithmetic never crosses a clock change.
func date(t time.Time, loc *time.Location) time.Time {
	y, m, d := t.In(loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// startOf is the first instant of the calendar date day in loc. Where a clock
// change skips midnight, time.Date can land on the day before.
func startOf(day time.Time, loc *time.Location) time.Time {
	y, m, d := day.Date()
	t := time.Date(y, m, d, 0, 0, 0, 0, loc)
	if t.Day() != d {
		t = time.Date(y, m, d, 1, 0, 0, 0, loc)
	}
	return t
}

func monday(day time.Time) time.Time {
	return day.AddDate(0, 0, -((int(day.Weekday()) + 6) % 7))
}

// buckets builds n consecutive periods of `days` days ending with the one
// that holds now; align maps a date to the first date of its period.
func buckets(recs []Record, account string, now time.Time, n, days int, align func(time.Time) time.Time) []Bucket {
	if n <= 0 {
		return nil
	}
	loc := now.Location()
	today := date(now, loc)
	last := align(today)
	out := make([]Bucket, n)
	index := make(map[time.Time]int, n)
	for i := range out {
		first := last.AddDate(0, 0, -days*(n-1-i))
		out[i].Start = startOf(first, loc)
		index[first] = i
	}
	for _, r := range recs {
		day := date(r.At, loc)
		if r.Account != account || day.After(today) {
			continue
		}
		if i, ok := index[align(day)]; ok {
			out[i].add(r)
		}
	}
	return out
}

// Daily returns the account's last n local calendar days; the last is today.
func Daily(recs []Record, account string, now time.Time, n int) []Bucket {
	return buckets(recs, account, now, n, 1, func(d time.Time) time.Time { return d })
}

// Weekly returns the account's last n weeks, Monday first; the last holds today.
func Weekly(recs []Record, account string, now time.Time, n int) []Bucket {
	return buckets(recs, account, now, n, 7, monday)
}

// Sum totals the account's records whose local date is in [from, now].
func Sum(recs []Record, account string, from, now time.Time) Totals {
	loc := now.Location()
	lo, hi := date(from, loc), date(now, loc)
	var t Totals
	for _, r := range recs {
		day := date(r.At, loc)
		if r.Account == account && !day.Before(lo) && !day.After(hi) {
			t.add(r)
		}
	}
	return t
}

// First is the time of the account's oldest record.
func First(recs []Record, account string) (time.Time, bool) {
	var first time.Time
	found := false
	for _, r := range recs {
		if r.Account == account && (!found || r.At.Before(first)) {
			first, found = r.At, true
		}
	}
	return first, found
}
