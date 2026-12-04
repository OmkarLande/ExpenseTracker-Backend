package domain_category

import (
	"context"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"ExpenseTracker-Backend/internal/utils"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const maxCustom = 50

// A user's view of every category: built-ins plus their own, with their edits applied.
const listSQL = `
	SELECT c.id, COALESCE(o.name, c.name), c.type, COALESCE(o.icon_set, c.icon_set),
	       COALESCE(o.icon_name, c.icon_name), COALESCE(o.icon_color, c.icon_color),
	       COALESCE(o.hidden, false), c.user_id IS NULL
	FROM categories c
	LEFT JOIN user_category_overrides o ON o.category_id = c.id AND o.user_id = $1
	WHERE c.user_id IS NULL OR c.user_id = $1
	ORDER BY c.id`

type Category struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	Type      int    `json:"type"` // 1 = expense, 2 = income
	IconSet   string `json:"icon_set"`
	IconName  string `json:"icon_name"`
	IconColor string `json:"icon_color"`
	Hidden    bool   `json:"hidden"`
	BuiltIn   bool   `json:"built_in"`
}

type input struct {
	Name      *string `json:"name"`
	Type      int     `json:"type"`
	IconSet   *string `json:"icon_set"`
	IconName  *string `json:"icon_name"`
	IconColor *string `json:"icon_color"`
	Hidden    *bool   `json:"hidden"`
}

var (
	hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	iconName = regexp.MustCompile(`^[a-z0-9-]{1,40}$`)
	iconSets = map[string]bool{"MaterialIcons": true, "FontAwesome5": true, "Ionicons": true}
)

func (in *input) valid() string {
	if in.Name != nil {
		*in.Name = strings.TrimSpace(*in.Name)
		if n := utf8.RuneCountInString(*in.Name); n < 1 || n > 30 {
			return "name must be 1-30 characters"
		}
	}
	if in.IconSet != nil && !iconSets[*in.IconSet] {
		return "unsupported icon set"
	}
	if in.IconName != nil && !iconName.MatchString(*in.IconName) {
		return "invalid icon name"
	}
	if in.IconColor != nil && !hexColor.MatchString(*in.IconColor) {
		return "icon_color must be #RRGGBB"
	}
	return ""
}

// List returns every category the user can see, in one shape for the app, the search and the reports.
func List(ctx context.Context, db *pgxpool.Pool, userID int64) ([]Category, error) {
	rows, err := db.Query(ctx, listSQL, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Category{}
	for rows.Next() {
		var c Category
		if err := rows.Scan(&c.ID, &c.Name, &c.Type, &c.IconSet, &c.IconName, &c.IconColor, &c.Hidden, &c.BuiltIn); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Names maps category id to the user's own name for it (used by emails).
func Names(ctx context.Context, db *pgxpool.Pool, userID int64) map[int]string {
	list, _ := List(ctx, db, userID)
	m := make(map[int]string, len(list))
	for _, c := range list {
		m[c.ID] = c.Name
	}
	return m
}

// ExistsFor reports whether the user may put a transaction in this category.
func ExistsFor(ctx context.Context, db *pgxpool.Pool, userID int64, id int) bool {
	var ok bool
	db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM categories WHERE id = $1 AND (user_id IS NULL OR user_id = $2))`, id, userID).Scan(&ok)
	return ok
}

func RegisterRoutes(r chi.Router, db *pgxpool.Pool, auth func(http.Handler) http.Handler) {
	fail := func(w http.ResponseWriter, code int, msg string) {
		utils.WriteJSON(w, code, map[string]string{"error": msg})
	}
	one := func(w http.ResponseWriter, code int, ctx context.Context, uid int64, id int) {
		list, _ := List(ctx, db, uid)
		for _, c := range list {
			if c.ID == id {
				utils.WriteJSON(w, code, c)
				return
			}
		}
		fail(w, http.StatusNotFound, "category not found")
	}

	r.Route("/categories", func(r chi.Router) {
		r.Use(auth)

		r.Get("/", func(w http.ResponseWriter, req *http.Request) {
			uid, _ := utils.GetUserIDFromContext(req.Context())
			list, err := List(req.Context(), db, uid)
			if err != nil {
				fail(w, http.StatusInternalServerError, "could not load categories")
				return
			}
			utils.WriteJSON(w, http.StatusOK, list)
		})

		r.Post("/", func(w http.ResponseWriter, req *http.Request) {
			uid, _ := utils.GetUserIDFromContext(req.Context())
			var in input
			if err := utils.DecodeJSON(req, &in); err != nil {
				fail(w, http.StatusBadRequest, err.Error())
				return
			}
			if in.Name == nil || in.IconSet == nil || in.IconName == nil || in.IconColor == nil || (in.Type != 1 && in.Type != 2) {
				fail(w, http.StatusBadRequest, "name, type, icon_set, icon_name and icon_color are required")
				return
			}
			if msg := in.valid(); msg != "" {
				fail(w, http.StatusBadRequest, msg)
				return
			}
			var n int
			if err := db.QueryRow(req.Context(), `SELECT COUNT(*) FROM categories WHERE user_id = $1`, uid).Scan(&n); err != nil || n >= maxCustom {
				fail(w, http.StatusBadRequest, "category limit reached")
				return
			}
			var id int
			err := db.QueryRow(req.Context(), `
				INSERT INTO categories (user_id, name, type, icon_set, icon_name, icon_color)
				VALUES ($1,$2,$3,$4,$5,$6) RETURNING id`,
				uid, *in.Name, in.Type, *in.IconSet, *in.IconName, *in.IconColor).Scan(&id)
			if err != nil {
				fail(w, http.StatusInternalServerError, "could not create category")
				return
			}
			one(w, http.StatusCreated, req.Context(), uid, id)
		})

		// edits and hide/restore for any category the user can see, built-in or their own
		r.Patch("/{id}", func(w http.ResponseWriter, req *http.Request) {
			uid, _ := utils.GetUserIDFromContext(req.Context())
			id, err := strconv.Atoi(chi.URLParam(req, "id"))
			if err != nil {
				fail(w, http.StatusBadRequest, "invalid category id")
				return
			}
			var in input
			if err := utils.DecodeJSON(req, &in); err != nil {
				fail(w, http.StatusBadRequest, err.Error())
				return
			}
			if msg := in.valid(); msg != "" {
				fail(w, http.StatusBadRequest, msg)
				return
			}
			if !ExistsFor(req.Context(), db, uid, id) {
				fail(w, http.StatusNotFound, "category not found")
				return
			}
			_, err = db.Exec(req.Context(), `
				INSERT INTO user_category_overrides (user_id, category_id, name, icon_set, icon_name, icon_color, hidden)
				VALUES ($1,$2,$3,$4,$5,$6,COALESCE($7,false))
				ON CONFLICT (user_id, category_id) DO UPDATE SET
				  name = COALESCE($3, user_category_overrides.name),
				  icon_set = COALESCE($4, user_category_overrides.icon_set),
				  icon_name = COALESCE($5, user_category_overrides.icon_name),
				  icon_color = COALESCE($6, user_category_overrides.icon_color),
				  hidden = COALESCE($7, user_category_overrides.hidden)`,
				uid, id, in.Name, in.IconSet, in.IconName, in.IconColor, in.Hidden)
			if err != nil {
				fail(w, http.StatusInternalServerError, "could not update category")
				return
			}
			one(w, http.StatusOK, req.Context(), uid, id)
		})
	})
}
