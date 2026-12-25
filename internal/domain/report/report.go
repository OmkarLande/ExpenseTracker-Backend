package domain_report

import (
	"context"
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	domain_category "ExpenseTracker-Backend/internal/domain/category"
	"ExpenseTracker-Backend/internal/utils"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"
)

const (
	dateLayout   = "2006-01-02"
	maxYears     = 5
	topN         = 10
	maxSchedules = 10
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
		r.Get("/schedules", h.ListSchedules)
		r.Post("/schedules", h.CreateSchedule)
		r.Patch("/schedules/{id}", h.UpdateSchedule)
		r.Delete("/schedules/{id}", h.DeleteSchedule)
		// v1.18.x apps: one schedule per user.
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

func firstOfNextMonth(now time.Time) time.Time {
	return time.Date(now.Year(), now.Month()+1, 1, 0, 0, 0, 0, time.UTC)
}

// ---- email -----------------------------------------------------------------

type emailTheme struct {
	Brand   string `json:"brand"`
	Accent  string `json:"accent"`
	Ink     string `json:"ink"`
	Bg      string `json:"bg"`
	Card    string `json:"card"`
	Income  string `json:"income"`
	Expense string `json:"expense"`
	Muted   string `json:"muted"`
	Footer  string `json:"footer"`
}

func defaultEmailTheme() emailTheme {
	return emailTheme{"Finny", "#1F6F54", "#14201B", "#F5F3EE", "#FFFFFF", "#2E8B57", "#C0392B", "#6B7A72",
		"Sent by Finny. Manage email reports in Profile > Email Reports."}
}

// loadTheme reads app_config.email_theme; missing or broken rows fall back to the defaults.
func (h *Handler) loadTheme(ctx context.Context) emailTheme {
	t := defaultEmailTheme()
	var raw []byte
	if err := h.db.QueryRow(ctx, `SELECT value FROM app_config WHERE key = 'email_theme'`).Scan(&raw); err == nil {
		_ = json.Unmarshal(raw, &t) // fields absent from the JSON keep their defaults
	}
	return t
}

// inr formats 1234567.5 as 12,34,567.50 (Indian grouping).
func inr(d decimal.Decimal) string {
	s := d.StringFixed(2)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	parts := strings.SplitN(s, ".", 2)
	i := parts[0]
	if len(i) > 3 {
		head, tail := i[:len(i)-3], i[len(i)-3:]
		var groups []string
		for len(head) > 2 {
			groups = append([]string{head[len(head)-2:]}, groups...)
			head = head[:len(head)-2]
		}
		if head != "" {
			groups = append([]string{head}, groups...)
		}
		i = strings.Join(groups, ",") + "," + tail
	}
	out := "₹" + i + "." + parts[1]
	if neg {
		out = "-" + out
	}
	return out
}

var catColors = []string{"#1F6F54", "#E0A030", "#C0675A", "#4C7FB0", "#8A6FB0", "#6FA88A", "#B0804C", "#7A8A94"}

type catTotal struct {
	name string
	sum  decimal.Decimal
}

func period(from, to time.Time) string {
	return from.Format("2 Jan 2006") + " – " + to.Format("2 Jan 2006")
}

// defaultEmailTemplate is the built-in look; a row in app_config (key "email_template", a JSON string
// holding the HTML) overrides it without a deploy.
//
//go:embed templates/report_email.html
var defaultEmailTemplate string

type catRow struct {
	Name, Amount, Color string
	Pct, Bar            int
}

type txRow struct {
	Date, Category, Desc, Sign, Amount, Color string
}

// emailData is everything a template can use: {{.Theme.Accent}}, {{.Net}}, {{range .Categories}} ...
type emailData struct {
	Theme                                emailTheme
	Name, Period                         string
	Net, NetColor, Income, Expense, Kept string
	IncPct, Count                        int
	Categories                           []catRow
	TopExpenses, TopIncome               []txRow
}

type ranked struct {
	row txRow
	amt decimal.Decimal
}

// top returns the n biggest rows, largest first.
func top(l []ranked, n int) []txRow {
	sort.Slice(l, func(i, j int) bool { return l[i].amt.GreaterThan(l[j].amt) })
	out := make([]txRow, 0, min(len(l), n))
	for _, r := range l[:min(len(l), n)] {
		out = append(out, r.row)
	}
	return out
}

func renderTemplate(src string, d emailData) (string, error) {
	t, err := template.New("email").Parse(src)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	if err := t.Execute(&b, d); err != nil {
		return "", err
	}
	return b.String(), nil
}

// render uses the database template when there is one and it works, else the built-in file.
func (h *Handler) render(ctx context.Context, d emailData) (string, error) {
	var raw []byte
	if err := h.db.QueryRow(ctx, `SELECT value FROM app_config WHERE key = 'email_template'`).Scan(&raw); err == nil {
		var src string
		if json.Unmarshal(raw, &src) == nil && strings.TrimSpace(src) != "" {
			if body, err := renderTemplate(src, d); err == nil {
				return body, nil
			} else {
				log.Printf("report: email_template from app_config failed, using the built-in one: %v", err)
			}
		}
	}
	return renderTemplate(defaultEmailTemplate, d)
}

// buildAndSend emails a summary of [from, to] (inclusive) to the user.
func (h *Handler) buildAndSend(ctx context.Context, userID int64, from, to time.Time) error {
	var email, name string
	if err := h.db.QueryRow(ctx, `SELECT email, name FROM users WHERE id = $1`, userID).Scan(&email, &name); err != nil {
		return err
	}
	// from/to are calendar days: the report covers the user's whole days, not UTC ones
	loc := utils.LocationFromContext(ctx)
	start := time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, loc)
	end := time.Date(to.Year(), to.Month(), to.Day()+1, 0, 0, 0, 0, loc)
	rows, err := h.db.Query(ctx, `
		SELECT date, type, category, amount, description FROM transactions
		WHERE user_id = $1 AND status = 1 AND date >= $2 AND date < $3
		ORDER BY date DESC, id DESC`, userID, start, end)
	if err != nil {
		return err
	}
	defer rows.Close()

	th := h.loadTheme(ctx)
	names := domain_category.Labels(ctx, h.db, userID)
	d := emailData{Theme: th, Name: name, Period: period(from, to)}
	var exps, incs []ranked
	income, expense := decimal.Zero, decimal.Zero
	byCat := map[string]decimal.Decimal{}
	for rows.Next() {
		var date time.Time
		var typ, cat int
		var amt decimal.Decimal
		var desc string
		if err := rows.Scan(&date, &typ, &cat, &amt, &desc); err != nil {
			return err
		}
		catName := names[cat]
		sign, color := "-", th.Expense
		if utils.TransactionType(typ) == utils.Income {
			income, sign, color = income.Add(amt), "+", th.Income
		} else {
			expense = expense.Add(amt)
			byCat[catName] = byCat[catName].Add(amt)
		}
		row := ranked{txRow{date.In(loc).Format("2 Jan"), catName, desc, sign, inr(amt), color}, amt}
		if sign == "+" {
			incs = append(incs, row)
		} else {
			exps = append(exps, row)
		}
		d.Count++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	d.TopExpenses, d.TopIncome = top(exps, topN), top(incs, topN)

	cats := make([]catTotal, 0, len(byCat))
	for c, v := range byCat {
		cats = append(cats, catTotal{c, v})
	}
	sort.Slice(cats, func(i, j int) bool { return cats[i].sum.GreaterThan(cats[j].sum) })
	hundred := decimal.NewFromInt(100)
	for i, c := range cats {
		pct := 0
		if expense.IsPositive() {
			pct = int(c.sum.Div(expense).Mul(hundred).Round(0).IntPart())
		}
		// bars are scaled to the biggest category so the top one fills the row
		bar := 2
		if top := cats[0].sum; top.IsPositive() {
			bar = max(int(c.sum.Div(top).Mul(hundred).Round(0).IntPart()), 2)
		}
		d.Categories = append(d.Categories, catRow{c.name, inr(c.sum), catColors[i%len(catColors)], pct, bar})
	}

	net := income.Sub(expense)
	d.Net, d.Income, d.Expense = inr(net), inr(income), inr(expense)
	d.NetColor = "#7FE0AE"
	if net.IsNegative() {
		d.NetColor = "#FF9B8E"
	}
	d.IncPct = 50
	if total := income.Add(expense); total.IsPositive() {
		d.IncPct = min(max(int(income.Div(total).Mul(hundred).Round(0).IntPart()), 2), 98)
	}
	if income.IsPositive() {
		k := net.Div(income).Mul(hundred).Round(0).IntPart()
		d.Kept = fmt.Sprintf("You kept %d%% of what you earned.", k)
		if k < 0 {
			d.Kept = "You spent more than you earned in this period."
		}
	}

	body, err := h.render(ctx, d)
	if err != nil {
		return err
	}
	return h.mail.SendHTML(email, fmt.Sprintf("Your %s report: %s to %s", th.Brand, from.Format("2 Jan"), to.Format("2 Jan 2006")), body)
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

// ---- schedules ---------------------------------------------------------------

type schedule struct {
	ID        int64     `json:"id"`
	Frequency string    `json:"frequency"`
	Enabled   bool      `json:"enabled"`
	NextRunAt time.Time `json:"next_run_at"`
}

func validFreq(f string) bool { return f == "weekly" || f == "monthly" || f == "yearly" }

// parseStart validates a first-run date. Monthly/yearly runs must start on day 1-28 so every month has that day.
func parseStart(freq, s string) (time.Time, error) {
	if s == "" {
		return firstOfNextMonth(time.Now().UTC()), nil
	}
	d, err := time.Parse(dateLayout, s)
	if err != nil || !d.After(time.Now().UTC()) {
		return d, errors.New("start_date must be a future YYYY-MM-DD date")
	}
	if freq != "weekly" && d.Day() > 28 {
		return d, errors.New("for monthly or yearly reports pick a day between 1 and 28")
	}
	return d, nil
}

func (h *Handler) ListSchedules(w http.ResponseWriter, r *http.Request) {
	userID, ok := utils.GetUserIDFromContext(r.Context())
	if !ok {
		fail(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	rows, err := h.db.Query(r.Context(), `SELECT id, frequency, enabled, next_run_at FROM report_schedules WHERE user_id = $1 ORDER BY id`, userID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "could not load schedules")
		return
	}
	defer rows.Close()
	out := []schedule{}
	for rows.Next() {
		var s schedule
		if err := rows.Scan(&s.ID, &s.Frequency, &s.Enabled, &s.NextRunAt); err == nil {
			out = append(out, s)
		}
	}
	utils.WriteJSON(w, http.StatusOK, out)
}

func (h *Handler) CreateSchedule(w http.ResponseWriter, r *http.Request) {
	userID, ok := utils.GetUserIDFromContext(r.Context())
	if !ok {
		fail(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var req struct {
		Frequency string `json:"frequency"`
		StartDate string `json:"start_date"`
	}
	if err := utils.DecodeJSON(r, &req); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if !validFreq(req.Frequency) {
		fail(w, http.StatusBadRequest, "frequency must be weekly, monthly or yearly")
		return
	}
	next, err := parseStart(req.Frequency, req.StartDate)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	var count int
	_ = h.db.QueryRow(r.Context(), `SELECT count(*) FROM report_schedules WHERE user_id = $1`, userID).Scan(&count)
	if count >= maxSchedules {
		fail(w, http.StatusBadRequest, fmt.Sprintf("you can have at most %d schedules", maxSchedules))
		return
	}
	s := schedule{Frequency: req.Frequency, Enabled: true, NextRunAt: next}
	if err := h.db.QueryRow(r.Context(),
		`INSERT INTO report_schedules (user_id, frequency, enabled, next_run_at) VALUES ($1, $2, TRUE, $3) RETURNING id`,
		userID, s.Frequency, next).Scan(&s.ID); err != nil {
		fail(w, http.StatusInternalServerError, "could not save schedule")
		return
	}
	utils.WriteJSON(w, http.StatusCreated, s)
}

// UpdateSchedule changes enabled and/or frequency and/or next run date of one schedule.
func (h *Handler) UpdateSchedule(w http.ResponseWriter, r *http.Request) {
	userID, ok := utils.GetUserIDFromContext(r.Context())
	if !ok {
		fail(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		fail(w, http.StatusBadRequest, "invalid id")
		return
	}
	var req struct {
		Enabled   *bool  `json:"enabled"`
		Frequency string `json:"frequency"`
		StartDate string `json:"start_date"`
	}
	if err := utils.DecodeJSON(r, &req); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	var s schedule
	err = h.db.QueryRow(r.Context(), `SELECT id, frequency, enabled, next_run_at FROM report_schedules WHERE id = $1 AND user_id = $2`, id, userID).
		Scan(&s.ID, &s.Frequency, &s.Enabled, &s.NextRunAt)
	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, http.StatusNotFound, "schedule not found")
		return
	} else if err != nil {
		fail(w, http.StatusInternalServerError, "could not load schedule")
		return
	}
	if req.Enabled != nil {
		s.Enabled = *req.Enabled
	}
	if req.Frequency != "" {
		if !validFreq(req.Frequency) {
			fail(w, http.StatusBadRequest, "frequency must be weekly, monthly or yearly")
			return
		}
		s.Frequency = req.Frequency
	}
	if req.StartDate != "" {
		next, err := parseStart(s.Frequency, req.StartDate)
		if err != nil {
			fail(w, http.StatusBadRequest, err.Error())
			return
		}
		s.NextRunAt = next
	}
	if _, err := h.db.Exec(r.Context(), `UPDATE report_schedules SET frequency = $1, enabled = $2, next_run_at = $3 WHERE id = $4 AND user_id = $5`,
		s.Frequency, s.Enabled, s.NextRunAt, id, userID); err != nil {
		fail(w, http.StatusInternalServerError, "could not save schedule")
		return
	}
	utils.WriteJSON(w, http.StatusOK, s)
}

func (h *Handler) DeleteSchedule(w http.ResponseWriter, r *http.Request) {
	userID, ok := utils.GetUserIDFromContext(r.Context())
	if !ok {
		fail(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		fail(w, http.StatusBadRequest, "invalid id")
		return
	}
	if _, err := h.db.Exec(r.Context(), `DELETE FROM report_schedules WHERE id = $1 AND user_id = $2`, id, userID); err != nil {
		fail(w, http.StatusInternalServerError, "could not delete schedule")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// GetSchedule / PutSchedule serve the v1.18.x app, which has a single schedule: the user's oldest one.
func (h *Handler) GetSchedule(w http.ResponseWriter, r *http.Request) {
	userID, ok := utils.GetUserIDFromContext(r.Context())
	if !ok {
		fail(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var s schedule
	err := h.db.QueryRow(r.Context(), `SELECT id, frequency, enabled, next_run_at FROM report_schedules WHERE user_id = $1 ORDER BY id LIMIT 1`, userID).
		Scan(&s.ID, &s.Frequency, &s.Enabled, &s.NextRunAt)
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
	if !validFreq(req.Frequency) {
		fail(w, http.StatusBadRequest, "frequency must be weekly, monthly or yearly")
		return
	}
	next, err := parseStart(req.Frequency, req.StartDate)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	s := schedule{Frequency: req.Frequency, Enabled: req.Enabled, NextRunAt: next}
	err = h.db.QueryRow(r.Context(), `UPDATE report_schedules SET frequency = $2, enabled = $3, next_run_at = $4
		WHERE id = (SELECT id FROM report_schedules WHERE user_id = $1 ORDER BY id LIMIT 1) RETURNING id`,
		userID, s.Frequency, s.Enabled, next).Scan(&s.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		err = h.db.QueryRow(r.Context(), `INSERT INTO report_schedules (user_id, frequency, enabled, next_run_at) VALUES ($1, $2, $3, $4) RETURNING id`,
			userID, s.Frequency, s.Enabled, next).Scan(&s.ID)
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "could not save schedule")
		return
	}
	utils.WriteJSON(w, http.StatusOK, s)
}

// RunDue sends every due scheduled report and moves each schedule forward. Meant for a daily n8n cron.
func (h *Handler) RunDue(w http.ResponseWriter, r *http.Request) {
	key := r.Header.Get("X-Internal-Key")
	if h.internalKey == "" || subtle.ConstantTimeCompare([]byte(key), []byte(h.internalKey)) != 1 {
		fail(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	// Sending every report can outlast the server's timeouts, which would cancel ctx midway.
	rc := http.NewResponseController(w)
	rc.SetReadDeadline(time.Time{})
	rc.SetWriteDeadline(time.Time{})
	ctx := r.Context()
	rows, err := h.db.Query(ctx, `SELECT id, user_id, frequency, next_run_at FROM report_schedules WHERE enabled AND next_run_at <= NOW()`)
	if err != nil {
		fail(w, http.StatusInternalServerError, "query failed")
		return
	}
	type due struct {
		id, userID int64
		freq       string
		at         time.Time
	}
	var list []due
	for rows.Next() {
		var d due
		if err := rows.Scan(&d.id, &d.userID, &d.freq, &d.at); err == nil {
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
		h.db.Exec(ctx, `UPDATE report_schedules SET next_run_at = $1 WHERE id = $2`, next, d.id)
	}
	utils.WriteJSON(w, http.StatusOK, map[string]int{"sent": sent, "failed": failed})
}
