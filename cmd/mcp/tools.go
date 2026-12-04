package main

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"ExpenseTracker-Backend/internal/utils"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func boolp(b bool) *bool { return &b }

var (
	readOnly = &mcp.ToolAnnotations{ReadOnlyHint: true}
	writes   = &mcp.ToolAnnotations{DestructiveHint: boolp(false)}
	destroys = &mcp.ToolAnnotations{DestructiveHint: boolp(true)}
)

func categoryHelp() string {
	ids := make([]int, 0, len(utils.CategoryNames))
	for id := range utils.CategoryNames {
		ids = append(ids, int(id))
	}
	sort.Ints(ids)
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = fmt.Sprintf("%d=%s", id, utils.CategoryNames[utils.TransactionCategory(id)])
	}
	return strings.Join(parts, ", ")
}

type filters struct {
	Query    string `json:"query,omitempty" jsonschema:"free-text search in descriptions and category names"`
	Category []int  `json:"category,omitempty" jsonschema:"category ids to include (see list_categories)"`
	Type     int    `json:"type,omitempty" jsonschema:"1 = expense, 2 = income; omit for both"`
	FromDate string `json:"from_date,omitempty" jsonschema:"start, RFC3339 e.g. 2026-12-01T00:00:00Z"`
	ToDate   string `json:"to_date,omitempty" jsonschema:"end, RFC3339 e.g. 2026-12-31T23:59:59Z"`
}

func (f filters) values() url.Values {
	q := url.Values{}
	set := func(k, v string) {
		if v != "" {
			q.Set(k, v)
		}
	}
	set("q", f.Query)
	set("from_date", f.FromDate)
	set("to_date", f.ToDate)
	if f.Type != 0 {
		q.Set("type", strconv.Itoa(f.Type))
	}
	ids := make([]string, len(f.Category))
	for i, c := range f.Category {
		ids[i] = strconv.Itoa(c)
	}
	set("category_ids", strings.Join(ids, ","))
	return q
}

type listArgs struct {
	filters
	AfterID int64  `json:"after_id,omitempty" jsonschema:"cursor: pass next_cursor from the previous page"`
	Limit   int    `json:"limit,omitempty" jsonschema:"page size 1-100, default 20"`
	Sort    string `json:"sort,omitempty" jsonschema:"newest (default), amount_asc or amount_desc"`
}

type addArgs struct {
	Amount      float64 `json:"amount" jsonschema:"positive amount"`
	Category    int     `json:"category" jsonschema:"category id 1-21 (see list_categories)"`
	Type        int     `json:"type" jsonschema:"1 = expense, 2 = income"`
	Description string  `json:"description,omitempty"`
	Date        string  `json:"date,omitempty" jsonschema:"RFC3339; defaults to now"`
}

type updateArgs struct {
	ID          int64    `json:"id"`
	Amount      *float64 `json:"amount,omitempty"`
	Category    *int     `json:"category,omitempty"`
	Type        *int     `json:"type,omitempty"`
	Description *string  `json:"description,omitempty"`
	Date        *string  `json:"date,omitempty" jsonschema:"RFC3339"`
}

type idArgs struct {
	ID int64 `json:"id"`
}

type rangeArgs struct {
	FromDate string `json:"from_date" jsonschema:"YYYY-MM-DD"`
	ToDate   string `json:"to_date" jsonschema:"YYYY-MM-DD"`
}

type none struct{}

func registerTools(s *mcp.Server, b *backend, rev *revoker) {
	add := func(name, title, desc string, ann *mcp.ToolAnnotations) *mcp.Tool {
		return &mcp.Tool{Name: name, Title: title, Description: desc, Annotations: ann}
	}

	mcp.AddTool(s, add("list_categories", "List categories", "Category ids and names. Transactions use these ids: "+categoryHelp(), readOnly),
		func(ctx context.Context, r *mcp.CallToolRequest, _ none) (*mcp.CallToolResult, any, error) {
			return text(categoryHelp())
		})

	mcp.AddTool(s, add("add_transaction", "Add transaction", "Record an expense or income.", writes),
		func(ctx context.Context, r *mcp.CallToolRequest, in addArgs) (*mcp.CallToolResult, any, error) {
			return call(ctx, r, b, "POST", "/transactions", nil, in)
		})

	mcp.AddTool(s, add("list_transactions", "List transactions", "List transactions, newest first, with filters and cursor pagination.", readOnly),
		func(ctx context.Context, r *mcp.CallToolRequest, in listArgs) (*mcp.CallToolResult, any, error) {
			q := in.values()
			if in.AfterID > 0 {
				q.Set("after_id", strconv.FormatInt(in.AfterID, 10))
			}
			if in.Limit > 0 {
				q.Set("limit", strconv.Itoa(in.Limit))
			}
			if in.Sort != "" {
				q.Set("sort", in.Sort)
			}
			return call(ctx, r, b, "GET", "/transactions", q, nil)
		})

	mcp.AddTool(s, add("get_transaction", "Get transaction", "Fetch one transaction by id.", readOnly),
		func(ctx context.Context, r *mcp.CallToolRequest, in idArgs) (*mcp.CallToolResult, any, error) {
			return call(ctx, r, b, "GET", "/transactions/"+strconv.FormatInt(in.ID, 10), nil, nil)
		})

	mcp.AddTool(s, add("update_transaction", "Update transaction", "Change fields of a transaction; omitted fields stay as they are.", writes),
		func(ctx context.Context, r *mcp.CallToolRequest, in updateArgs) (*mcp.CallToolResult, any, error) {
			body := map[string]any{}
			if in.Amount != nil {
				body["amount"] = *in.Amount
			}
			if in.Category != nil {
				body["category"] = *in.Category
			}
			if in.Type != nil {
				body["type"] = *in.Type
			}
			if in.Description != nil {
				body["description"] = *in.Description
			}
			if in.Date != nil {
				body["date"] = *in.Date
			}
			return call(ctx, r, b, "PATCH", "/transactions/"+strconv.FormatInt(in.ID, 10), nil, body)
		})

	mcp.AddTool(s, add("delete_transaction", "Delete transaction", "Soft-delete a transaction (status 2). It no longer counts in totals.", destroys),
		func(ctx context.Context, r *mcp.CallToolRequest, in idArgs) (*mcp.CallToolResult, any, error) {
			return call(ctx, r, b, "PATCH", "/transactions/"+strconv.FormatInt(in.ID, 10)+"/status", nil, map[string]int{"status": 2})
		})

	mcp.AddTool(s, add("spending_summary", "Spending summary", "Totals for expense and income plus a per-category breakdown for the given filters.", readOnly),
		func(ctx context.Context, r *mcp.CallToolRequest, in filters) (*mcp.CallToolResult, any, error) {
			return call(ctx, r, b, "GET", "/transactions/info", in.values(), nil)
		})

	mcp.AddTool(s, add("analytics", "Analytics", "Weekly, monthly and yearly expense/income series for charts.", readOnly),
		func(ctx context.Context, r *mcp.CallToolRequest, _ none) (*mcp.CallToolResult, any, error) {
			return call(ctx, r, b, "GET", "/transactions/analytics", nil, nil)
		})

	mcp.AddTool(s, add("get_profile", "Get profile", "The signed-in user's profile and feature flags.", readOnly),
		func(ctx context.Context, r *mcp.CallToolRequest, _ none) (*mcp.CallToolResult, any, error) {
			return call(ctx, r, b, "GET", "/users/me", nil, nil)
		})

	mcp.AddTool(s, add("list_report_schedules", "List report schedules", "Scheduled email reports for the user.", readOnly),
		func(ctx context.Context, r *mcp.CallToolRequest, _ none) (*mcp.CallToolResult, any, error) {
			return call(ctx, r, b, "GET", "/reports/schedules", nil, nil)
		})

	mcp.AddTool(s, add("sign_out_everywhere", "Sign out all AI apps", "Revoke every AI app connected to Finny for this user, including the one calling this. They must sign in again to reconnect.", destroys),
		func(ctx context.Context, r *mcp.CallToolRequest, _ none) (*mcp.CallToolResult, any, error) {
			uid, _, err := caller(r)
			if err != nil {
				return nil, nil, err
			}
			if err := rev.revokeAll(uid); err != nil {
				return nil, nil, fmt.Errorf("could not save the revocation, nothing was revoked")
			}
			return text("All AI apps are signed out of Finny.")
		})

	mcp.AddTool(s, add("send_report", "Email a report", "Email the user an expense report for a date range right now.", &mcp.ToolAnnotations{DestructiveHint: boolp(false), OpenWorldHint: boolp(true)}),
		func(ctx context.Context, r *mcp.CallToolRequest, in rangeArgs) (*mcp.CallToolResult, any, error) {
			return call(ctx, r, b, "POST", "/reports/send", nil, in)
		})
}

func text(s string) (*mcp.CallToolResult, any, error) {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: s}}}, nil, nil
}

// caller returns the signed-in user's id and their backend access token from the bearer token.
func caller(r *mcp.CallToolRequest) (int64, string, error) {
	if r.Extra == nil || r.Extra.TokenInfo == nil {
		return 0, "", fmt.Errorf("not signed in")
	}
	uid, err := strconv.ParseInt(r.Extra.TokenInfo.UserID, 10, 64)
	tok, _ := r.Extra.TokenInfo.Extra["backend"].(string)
	if err != nil || tok == "" {
		return 0, "", fmt.Errorf("not signed in")
	}
	return uid, tok, nil
}

// call runs one backend request as the user from the request's bearer token.
func call(ctx context.Context, r *mcp.CallToolRequest, b *backend, method, path string, q url.Values, body any) (*mcp.CallToolResult, any, error) {
	_, tok, err := caller(r)
	if err != nil {
		return nil, nil, err
	}
	out, err := b.do(ctx, tok, method, path, q, body)
	if err != nil {
		return nil, nil, err
	}
	return text(out)
}
