package domain_report

import (
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

func TestInr(t *testing.T) {
	cases := map[string]string{
		"0":          "₹0.00",
		"950.5":      "₹950.50",
		"1234567.5":  "₹12,34,567.50",
		"100000":     "₹1,00,000.00",
		"-92504.834": "-₹92,504.83",
	}
	for in, want := range cases {
		if got := inr(decimal.RequireFromString(in)); got != want {
			t.Errorf("inr(%s) = %s, want %s", in, got, want)
		}
	}
}

func TestValidateRange(t *testing.T) {
	if _, _, err := validateRange("2026-01-01", "2031-01-01"); err != nil {
		t.Errorf("exactly 5 years should pass: %v", err)
	}
	if _, _, err := validateRange("2026-01-01", "2031-01-02"); err == nil {
		t.Error("over 5 years should fail")
	}
	if _, _, err := validateRange("2026-02-01", "2026-01-01"); err == nil {
		t.Error("reversed range should fail")
	}
}

func TestParseStart(t *testing.T) {
	future := time.Now().UTC().AddDate(0, 0, 40)
	day29 := time.Date(future.Year(), future.Month(), 29, 0, 0, 0, 0, time.UTC)
	if !day29.After(time.Now().UTC()) {
		day29 = day29.AddDate(0, 1, 0)
	}
	if _, err := parseStart("monthly", day29.Format(dateLayout)); err == nil {
		t.Error("monthly on the 29th should fail")
	}
	if _, err := parseStart("weekly", day29.Format(dateLayout)); err != nil {
		t.Errorf("weekly on the 29th is fine: %v", err)
	}
	if _, err := parseStart("monthly", "2020-01-01"); err == nil {
		t.Error("past date should fail")
	}
}
func sample() emailData {
	return emailData{
		Theme: defaultEmailTheme(), Name: "Omkar <b>", Period: "1 Oct 2026 – 28 Nov 2026",
		Net: "₹26,549.10", NetColor: "#7FE0AE", Income: "₹2,35,331.90", Expense: "₹2,08,782.80",
		Kept: "You kept 11% of what you earned.", IncPct: 53, Count: 2,
		Categories:  []catRow{{"Food", "₹26,410.75", "#1F6F54", 13, 13}},
		TopExpenses: []txRow{{"28 Nov", "Food", "Lunch", "-", "₹324.88", "#C0392B"}},
		TopIncome:   []txRow{{"27 Nov", "Salary", "", "+", "₹50,000.00", "#2E8B57"}},
	}
}

func TestDefaultTemplateRenders(t *testing.T) {
	body, err := renderTemplate(defaultEmailTemplate, sample())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"₹26,549.10", "Food", "Hi Omkar &lt;b&gt;", "#14201B", "Where your money went", "Biggest expenses", "Biggest income"} {
		if !strings.Contains(body, want) {
			t.Errorf("rendered email is missing %q", want)
		}
	}
	if strings.Contains(body, "ZgotmplZ") {
		t.Error("a theme value was rejected by the CSS sanitiser")
	}
}

func TestBrokenCustomTemplateIsAnError(t *testing.T) {
	if _, err := renderTemplate("<p>{{.Nope}}</p>", sample()); err == nil {
		t.Error("an unknown field should fail so the caller can fall back to the default")
	}
	if _, err := renderTemplate("{{if}}", sample()); err == nil {
		t.Error("a syntax error should fail")
	}
}

func TestTopKeepsTheBiggest(t *testing.T) {
	mk := func(a string) ranked {
		d := decimal.RequireFromString(a)
		return ranked{txRow{Amount: a}, d}
	}
	got := top([]ranked{mk("5"), mk("900"), mk("40"), mk("700")}, 2)
	if len(got) != 2 || got[0].Amount != "900" || got[1].Amount != "700" {
		t.Errorf("top = %v, want 900 then 700", got)
	}
	if n := len(top(nil, 10)); n != 0 {
		t.Errorf("empty input should give no rows, got %d", n)
	}
}

// A custom or renamed category reaches the email with its emoji, in the breakdown and both top lists.
func TestEmojiCategoryLabelsRender(t *testing.T) {
	d := sample()
	d.Categories = []catRow{{"🍔 Contro", "₹100.00", "#1F6F54", 100, 100}}
	d.TopExpenses = []txRow{{"28 Nov", "🍔 Contro", "", "-", "₹100.00", "#C0392B"}}
	d.TopIncome = []txRow{{"27 Nov", "💸 Salary", "", "+", "₹50,000.00", "#2E8B57"}}
	body, err := renderTemplate(defaultEmailTemplate, d)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(body, "🍔 Contro") != 2 || !strings.Contains(body, "💸 Salary") {
		t.Error("emoji category label missing from the rendered email")
	}
}
