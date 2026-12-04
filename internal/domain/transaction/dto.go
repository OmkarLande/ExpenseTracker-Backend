package domain_transaction

import (
	"errors"
	"time"

	"ExpenseTracker-Backend/internal/utils"

	"github.com/shopspring/decimal"
)

// Request
type CreateTransactionRequest struct {
	Amount      decimal.Decimal `json:"amount" validate:"required"`
	Category    int             `json:"category" validate:"required"`
	Type        int             `json:"type" validate:"required"`
	Description string          `json:"description"`
	Date        time.Time       `json:"date"`
	Status      int             `json:"status"`     // 0 or 1 = active, 4 = draft
	ClientRef   string          `json:"client_ref"` // optional idempotency key: the same key never creates a second transaction
}

func (r *CreateTransactionRequest) Validate() error {
	if r.Status != 0 && r.Status != int(utils.Active) && r.Status != int(utils.Draft) {
		return errors.New("invalid status")
	}
	if len(r.ClientRef) > 80 {
		return errors.New("client_ref too long")
	}
	if r.Amount.LessThanOrEqual(decimal.NewFromInt(0)) {
		return errors.New("amount must be greater than zero")
	}

	if r.Category < 1 {
		return errors.New("invalid category value")
	}

	if r.Type != 1 && r.Type != 2 {
		return errors.New("invalid transaction type")
	}

	if r.Date.IsZero() {
		r.Date = time.Now()
	}

	return nil
}

type UpdateTransactionRequest struct {
	Amount      *decimal.Decimal `json:"amount"`
	Category    *int             `json:"category"`
	Type        *int             `json:"type"`
	Description *string          `json:"description"`
	Date        *time.Time       `json:"date"`
	Status      *int             `json:"status"` // 1 approves a draft; deleting goes through /status
}

func (r *UpdateTransactionRequest) Validate() error {
	if r.Status != nil && *r.Status != int(utils.Active) && *r.Status != int(utils.Draft) {
		return errors.New("invalid status")
	}
	if r.Amount != nil && r.Amount.LessThanOrEqual(decimal.NewFromInt(0)) {
		return errors.New("amount must be greater than zero")
	}
	if r.Category != nil && (*r.Category < 1) {
		return errors.New("invalid category value")
	}
	if r.Type != nil && (*r.Type != 1 && *r.Type != 2) {
		return errors.New("invalid transaction type")
	}
	return nil
}

type UpdateTransactionStatusRequest struct {
	Status int `json:"status" validate:"required"`
}

type TransactionResponse struct {
	ID          int64   `json:"id"`
	Amount      float64 `json:"amount"`
	Category    int     `json:"category"`
	Type        int     `json:"type"`
	Description string  `json:"description"`
	Date        string  `json:"date"`
	Status      int     `json:"status"`
}

// Cursor Pagination
type TransactionListRequest struct {
	Search      string `json:"q"`
	Category    *int   `json:"category"`
	CategoryIDs []int  `json:"category_ids"`
	Type        *int   `json:"type"`
	Status      *int   `json:"status"`
	FromDate    string `json:"from_date"`
	ToDate      string `json:"to_date"`
	AfterID     int64  `json:"after_id"`
	Limit       int    `json:"limit"`
	Sort        string `json:"sort"` // newest, amount_asc, amount_desc
}

type TransactionListResponse struct {
	Items      []TransactionResponse `json:"items"`
	NextCursor int64                 `json:"next_cursor"`
	HasMore    bool                  `json:"has_more"`
	Limit      int                   `json:"limit"`
}

type CategorySummary struct {
	Category int     `json:"category"`
	Count    int64   `json:"count"`
	Amount   float64 `json:"amount"`
}

type TransactionInfoRequest struct {
	Search      string `json:"q"`
	Category    *int   `json:"category"`
	CategoryIDs []int  `json:"category_ids"`
	Type        *int   `json:"type"`
	Status      *int   `json:"status"`
	FromDate    string `json:"from_date"`
	ToDate      string `json:"to_date"`
}

type TransactionInfoResponse struct {
	TotalTransactions int64             `json:"total_transactions"`
	TotalExpense      float64           `json:"total_expense"`
	TotalIncome       float64           `json:"total_income"`
	CategorySummary   []CategorySummary `json:"category_summary"`
}

type AnalyticsData struct {
	Labels       []string  `json:"labels"`
	Expense      []float64 `json:"expense"`
	Income       []float64 `json:"income"`
	TotalExpense float64   `json:"total_expense"`
	TotalIncome  float64   `json:"total_income"`
	Net          float64   `json:"net"`
}

type TransactionAnalyticsResponse struct {
	Weekly  AnalyticsData `json:"weekly"`
	Monthly AnalyticsData `json:"monthly"`
	Yearly  AnalyticsData `json:"yearly"`
}

