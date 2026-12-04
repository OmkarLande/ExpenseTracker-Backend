package domain_transaction

import (
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"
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

func TestCreateRequestDraftFields(t *testing.T) {
	ok := func(r CreateTransactionRequest) bool { r.Amount = decimal.NewFromInt(1); r.Category = 21; r.Type = 1; return r.Validate() == nil }
	if !ok(CreateTransactionRequest{}) || !ok(CreateTransactionRequest{Status: 4, ClientRef: "sms:12"}) {
		t.Error("default and draft requests must validate")
	}
	if ok(CreateTransactionRequest{Status: 2}) || ok(CreateTransactionRequest{Status: 3}) {
		t.Error("only active or draft can be created")
	}
	if ok(CreateTransactionRequest{ClientRef: strings.Repeat("x", 81)}) {
		t.Error("overlong client_ref must be rejected")
	}
	three, one := 3, 1
	if (&UpdateTransactionRequest{Status: &three}).Validate() == nil || (&UpdateTransactionRequest{Status: &one}).Validate() != nil {
		t.Error("an update may only set status 1 or 4")
	}
}
