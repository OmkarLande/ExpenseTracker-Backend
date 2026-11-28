package domain_report

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"html"
	"net/http"
	"strings"
	"time"

	"ExpenseTracker-Backend/internal/utils"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"
)

const (
	dateLayout = "2006-01-02"
	maxYears   = 5
	maxRows    = 1000
)

type Mailer interface {
	SendHTML(to, subject, html string) error
}

type Handler struct {
	db          *pgxpool.Pool
	mail        Mailer
	internalKey string
}

func NewHandler(db *pgxpool.Pool, mail Mailer, internalKey string) *Handler {
	return &Handler{db: db, mail: mail, internalKey: internalKey}
}

func RegisterRoutes(r chi.Router, h *Handler, auth func(http.Handler) http.Handler) {
	r.Route("/reports", func(r chi.Router) {
		r.Use(auth)
		r.Post("/send", h.Send)
		r.Get("/schedule", h.GetSchedule)
		r.Put("/schedule", h.PutSchedule)
	})
	// Called daily by n8n.
	r.Post("/internal/reports/run-due", h.RunDue)
}

func fail(w http.ResponseWriter, status int, msg string) {
	utils.WriteJSON(w, status, map[string]string{"error": msg})
}

// validateRange parses from/to and enforces from <= to and a span of at most 5 years.
func validateRange(from, to string) (time.Time, time.Time, error) {
	f, err1 := time.Parse(dateLayout, from)
	t, err2 := time.Parse(dateLayout, to)
	if err1 != nil || err2 != nil {
		return f, t, errors.New("from_date and to_date must be YYYY-MM-DD")
	}
	if t.Before(f) {
		return f, t, errors.New("to_date must not be before from_date")
	}
	if t.After(f.AddDate(maxYears, 0, 0)) {
		return f, t, fmt.Errorf("date range cannot exceed %d years", maxYears)
	}
	return f, t, nil
}

func shift(t time.Time, freq string, dir int) time.Time {
	switch freq {
	case "weekly":
		return t.AddDate(0, 0, 7*dir)
	case "yearly":
		return t.AddDate(dir, 0, 0)
	}
	return t.AddDate(0, dir, 0)
}

// firstOfNextMonth is the default start of a new schedule.
func firstOfNextMonth(now time.Time) time.Time {
	return time.Date(now.Year(), now.Month()+1, 1, 0, 0, 0, 0, time.UTC)
}

// buildAndSend emails a summary of [from, to] (inclusive) to the user.
func (h *Handler) buildAndSend(ctx context.Context, userID int64, from, to time.Time) error {
	var email, name string
	if err := h.db.QueryRow(ctx, `SELECT email, name FROM users WHERE id = $1`, userID).Scan(&email, &name); err != nil {
		return err
	}
	rows, err := h.db.Query(ctx, `
		SELECT date, type, category, amount, description FROM transactions
		WHERE user_id = $1 AND status = 1 AND date >= $2 AND date < $3
		ORDER BY date DESC`, userID, from, to.AddDate(0, 0, 1))
	if err != nil {
		return err
	}
	defer rows.Close()

	income, expense := decimal.Zero, decimal.Zero
	byCat := map[string]decimal.Decimal{}
	var lines strings.Builder
	n := 0
	for rows.Next() {
		var d time.Time
		var typ, cat int
		var amt decimal.Decimal
		var desc string
		if err := rows.Scan(&d, &typ, &cat, &amt, &desc); err != nil {
			return err
		}
		catName := utils.CategoryNames[utils.TransactionCategory(cat)]
		sign := "-"
		if utils.TransactionType(typ) == utils.Income {
			income, sign = income.Add(amt), "+"
		} else {
			expense = expense.Add(amt)
			byCat[catName] = byCat[catName].Add(amt)
		}
		if n++; n <= maxRows {
			fmt.Fprintf(&lines, "<tr><td>%s</td><td>%s</td><td align=right>%sRs %s</td><td>%s</td></tr>",
				d.Format(dateLayout), catName, sign, amt.StringFixed(2), html.EscapeString(desc))
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}

	var cats strings.Builder
	for c, v := range byCat {
		fmt.Fprintf(&cats, "<tr><td>%s</td><td align=right>Rs %s</td></tr>", c, v.StringFixed(2))
	}
	more := ""
	if n > maxRows {
		more = fmt.Sprintf("<p>Showing the latest %d of %d transactions.</p>", maxRows, n)
	}
	body := fmt.Sprintf(`<div style="font-family:sans-serif;max-width:640px">
<h2>Your Finny report</h2><p>Hi %s, here is your summary for %s to %s.</p>
<p><b>Income:</b> Rs %s &nbsp; <b>Expense:</b> Rs %s &nbsp; <b>Net:</b> Rs %s</p>
<h3>Spending by category</h3><table cellpadding=4>%s</table>
<h3>Transactions (%d)</h3><table cellpadding=4>%s</table>%s</div>`,
		html.EscapeString(name), from.Format(dateLayout), to.Format(dateLayout),
		income.StringFixed(2), expense.StringFixed(2), income.Sub(expense).StringFixed(2), cats.String(), n, lines.String(), more)
	return h.mail.SendHTML(email, fmt.Sprintf("Finny report %s to %s", from.Format(dateLayout), to.Format(dateLayout)), body)
}

// Send emails a report for a custom date range, right now.
func (h *Handler) Send(w http.ResponseWriter, r *http.Request) {
	userID, ok := utils.GetUserIDFromContext(r.Context())
	if !ok {
		fail(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var req struct {
		FromDate string `json:"from_date"`
		ToDate   string `json:"to_date"`
	}
	if err := utils.DecodeJSON(r, &req); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	from, to, err := validateRange(req.FromDate, req.ToDate)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := h.buildAndSend(r.Context(), userID, from, to); err != nil {
		fail(w, http.StatusInternalServerError, "could not send report")
		return
	}
	utils.WriteJSON(w, http.StatusOK, map[string]string{"message": "report sent"})
}

type schedule struct {
	Frequency string    `json:"frequency"`
	Enabled   bool      `json:"enabled"`
	NextRunAt time.Time `json:"next_run_at"`
}

func (h *Handler) GetSchedule(w http.ResponseWriter, r *http.Request) {
	userID, ok := utils.GetUserIDFromContext(r.Context())
	if !ok {
		fail(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var s schedule
	err := h.db.QueryRow(r.Context(), `SELECT frequency, enabled, next_run_at FROM report_schedules WHERE user_id = $1`, userID).
		Scan(&s.Frequency, &s.Enabled, &s.NextRunAt)
	if errors.Is(err, pgx.ErrNoRows) {
		utils.WriteJSON(w, http.StatusOK, schedule{Frequency: "monthly", NextRunAt: firstOfNextMonth(time.Now().UTC())})
		return
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "could not load schedule")
		return
	}
	utils.WriteJSON(w, http.StatusOK, s)
}

// PutSchedule creates or updates the schedule. start_date is optional (defaults to the 1st of next month).
func (h *Handler) PutSchedule(w http.ResponseWriter, r *http.Request) {
	userID, ok := utils.GetUserIDFromContext(r.Context())
	if !ok {
		fail(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var req struct {
		Frequency string `json:"frequency"`
		Enabled   bool   `json:"enabled"`
		StartDate string `json:"start_date"`
	}
	if err := utils.DecodeJSON(r, &req); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Frequency != "weekly" && req.Frequency != "monthly" && req.Frequency != "yearly" {
		fail(w, http.StatusBadRequest, "frequency must be weekly, monthly or yearly")
		return
	}
	next := firstOfNextMonth(time.Now().UTC())
	if req.StartDate != "" {
		d, err := time.Parse(dateLayout, req.StartDate)
		if err != nil || !d.After(time.Now().UTC()) {
			fail(w, http.StatusBadRequest, "start_date must be a future YYYY-MM-DD date")
			return
		}
		next = d
	}
	_, err := h.db.Exec(r.Context(), `
		INSERT INTO report_schedules (user_id, frequency, enabled, next_run_at) VALUES ($1, $2, $3, $4)
		ON CONFLICT (user_id) DO UPDATE SET frequency = $2, enabled = $3, next_run_at = $4`,
		userID, req.Frequency, req.Enabled, next)
	if err != nil {
		fail(w, http.StatusInternalServerError, "could not save schedule")
		return
	}
	utils.WriteJSON(w, http.StatusOK, schedule{Frequency: req.Frequency, Enabled: req.Enabled, NextRunAt: next})
}

// RunDue sends every due scheduled report and moves each schedule forward. Meant for a daily n8n cron.
func (h *Handler) RunDue(w http.ResponseWriter, r *http.Request) {
	key := r.Header.Get("X-Internal-Key")
	if h.internalKey == "" || subtle.ConstantTimeCompare([]byte(key), []byte(h.internalKey)) != 1 {
		fail(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	ctx := r.Context()
	rows, err := h.db.Query(ctx, `SELECT user_id, frequency, next_run_at FROM report_schedules WHERE enabled AND next_run_at <= NOW()`)
	if err != nil {
		fail(w, http.StatusInternalServerError, "query failed")
		return
	}
	type due struct {
		userID int64
		freq   string
		at     time.Time
	}
	var list []due
	for rows.Next() {
		var d due
		if err := rows.Scan(&d.userID, &d.freq, &d.at); err == nil {
			list = append(list, d)
		}
	}
	rows.Close()

	sent, failed := 0, 0
	for _, d := range list {
		// Covers the period that just ended: [next_run_at - 1 period, next_run_at - 1 day].
		if err := h.buildAndSend(ctx, d.userID, shift(d.at, d.freq, -1), d.at.AddDate(0, 0, -1)); err != nil {
			failed++ // next_run_at stays put, so tomorrow's run retries
			continue
		}
		sent++
		next := shift(d.at, d.freq, 1)
		for !next.After(time.Now()) { // catch up if the cron was down for a while
			next = shift(next, d.freq, 1)
		}
		h.db.Exec(ctx, `UPDATE report_schedules SET next_run_at = $1 WHERE user_id = $2`, next, d.userID)
	}
	utils.WriteJSON(w, http.StatusOK, map[string]int{"sent": sent, "failed": failed})
}