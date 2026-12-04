package domain_transaction

import (
	"testing"
	"time"
)

func TestDateBound(t *testing.T) {
	ist, _ := time.LoadLocation("Asia/Kolkata")
	from, op, ok := dateBound("2026-12-04", false, ist)
	if !ok || op != ">=" || !from.Equal(time.Date(2026, 12, 3, 18, 30, 0, 0, time.UTC)) {
		t.Errorf("from: %v %s %v", from, op, ok)
	}
	// to_date is the whole day: up to (not including) the next IST midnight, so a 23:59 IST sale is still in
	to, op, ok := dateBound("2026-12-04", true, ist)
	if !ok || op != "<" || !to.Equal(time.Date(2026, 12, 4, 18, 30, 0, 0, time.UTC)) {
		t.Errorf("to: %v %s %v", to, op, ok)
	}
	// older clients send an exact instant: unchanged
	legacy, op, ok := dateBound("2026-12-03T18:30:00.000Z", true, ist)
	if !ok || op != "<=" || !legacy.Equal(time.Date(2026, 12, 3, 18, 30, 0, 0, time.UTC)) {
		t.Errorf("legacy: %v %s %v", legacy, op, ok)
	}
	if _, _, ok := dateBound("yesterday", false, ist); ok {
		t.Error("garbage must be ignored")
	}
}
