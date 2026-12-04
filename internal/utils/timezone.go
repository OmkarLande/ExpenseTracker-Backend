package utils

import (
	"context"
	"time"
	_ "time/tzdata" // the runtime image has no zoneinfo, so ship it inside the binary

	"ExpenseTracker-Backend/internal/types"
)

// shortcut: the app is INR-only, so clients that send no timezone are treated as India time.
// Upgrade to a per-user timezone column if the app is ever used elsewhere.
const DefaultTimezone = "Asia/Kolkata"

// ParseLocation resolves an IANA name such as "Asia/Kolkata"; anything unknown falls back to the default.
func ParseLocation(name string) *time.Location {
	if name != "" {
		if loc, err := time.LoadLocation(name); err == nil {
			return loc
		}
	}
	loc, err := time.LoadLocation(DefaultTimezone)
	if err != nil {
		return time.UTC
	}
	return loc
}

// LocationFromContext is the requesting user's timezone (set by middleware.TimezoneMiddleware).
func LocationFromContext(ctx context.Context) *time.Location {
	if loc, ok := ctx.Value(types.LocationContextKey).(*time.Location); ok {
		return loc
	}
	return ParseLocation("")
}
