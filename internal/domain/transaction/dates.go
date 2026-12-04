package domain_transaction

import "time"

// dateBound reads a from_date / to_date filter.
// A plain YYYY-MM-DD is a calendar day in the user's timezone: from_date starts at the beginning of that day and
// to_date ends at the beginning of the next one (exclusive), so both ends include the whole day whatever time was stored.
// Full RFC3339 timestamps (older app versions) keep their exact-instant meaning.
func dateBound(s string, end bool, loc *time.Location) (t time.Time, op string, ok bool) {
	if d, err := time.ParseInLocation("2006-01-02", s, loc); err == nil {
		if end {
			return d.AddDate(0, 0, 1), "<", true
		}
		return d, ">=", true
	}
	if ts, err := time.Parse(time.RFC3339, s); err == nil {
		if end {
			return ts, "<=", true
		}
		return ts, ">=", true
	}
	return time.Time{}, "", false
}
