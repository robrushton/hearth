package main

import (
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// Channel order and categories. Channels have a position and an optional
// category (0 = none, listed above the categories); categories have their
// own order. Managers rearrange both by dragging, which sends the whole
// layout in one PUT /api/layout.

type Category struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Position int    `json:"position"`
}

func migrateCategories(db *sql.DB) error {
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS categories (
  id       INTEGER PRIMARY KEY AUTOINCREMENT,
  name     TEXT NOT NULL,
  position INTEGER NOT NULL DEFAULT 0
)`); err != nil {
		return err
	}
	for _, col := range []string{"position", "category_id"} {
		var has int
		if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('channels') WHERE name = ?`, col).Scan(&has); err != nil {
			return err
		}
		if has == 0 {
			if _, err := db.Exec(`ALTER TABLE channels ADD COLUMN ` + col + ` INTEGER NOT NULL DEFAULT 0`); err != nil {
				return err
			}
		}
	}
	// Once: put existing channels in "Text channels" and "Voice channels"
	// categories, so the sidebar looks as it did.
	var done int
	db.QueryRow(`SELECT COUNT(*) FROM settings WHERE key = 'categories_v1'`).Scan(&done)
	if done > 0 {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, kind := range []string{"text", "voice"} {
		name := map[string]string{"text": "Text channels", "voice": "Voice channels"}[kind]
		res, err := tx.Exec(`INSERT INTO categories(name, position) VALUES (?, ?)`, name, i)
		if err != nil {
			return err
		}
		id, _ := res.LastInsertId()
		if _, err := tx.Exec(`UPDATE channels SET category_id = ?, position = id WHERE kind = ?`, id, kind); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`INSERT INTO settings(key, value) VALUES ('categories_v1', '1')`); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *server) categories() ([]Category, error) {
	rows, err := s.db.Query(`SELECT id, name, position FROM categories ORDER BY position, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Category{}
	for rows.Next() {
		var c Category
		if err := rows.Scan(&c.ID, &c.Name, &c.Position); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *server) categoryExists(id int64) bool {
	if id == 0 {
		return true
	}
	var n int
	s.db.QueryRow(`SELECT COUNT(*) FROM categories WHERE id = ?`, id).Scan(&n)
	return n > 0
}

func cleanCategoryName(n string) (string, bool) {
	n = strings.TrimSpace(n)
	return n, n != "" && len(n) <= 40
}

// GET /api/categories
func (s *server) listCategories(w http.ResponseWriter, r *http.Request, user string) {
	cats, err := s.categories()
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, cats)
}

// POST /api/categories {"name": "..."}
func (s *server) createCategory(w http.ResponseWriter, r *http.Request, user string) {
	if !s.can(user, PermManageChannels) {
		httpErr(w, 403, errForbidden.Error())
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	name, ok := cleanCategoryName(in.Name)
	if !ok {
		httpErr(w, 400, "category names are 1-40 characters")
		return
	}
	res, err := s.db.Exec(`INSERT INTO categories(name, position) VALUES (?, (SELECT COALESCE(MAX(position), -1) + 1 FROM categories))`, name)
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	id, _ := res.LastInsertId()
	s.hub.broadcast(event{Type: "layout_changed"})
	writeJSON(w, 201, Category{ID: id, Name: name})
}

// PATCH /api/categories/{id} {"name": "..."}
func (s *server) renameCategory(w http.ResponseWriter, r *http.Request, user string) {
	if !s.can(user, PermManageChannels) {
		httpErr(w, 403, errForbidden.Error())
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var in struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	name, ok := cleanCategoryName(in.Name)
	if !ok {
		httpErr(w, 400, "category names are 1-40 characters")
		return
	}
	res, err := s.db.Exec(`UPDATE categories SET name = ? WHERE id = ?`, name, id)
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		httpErr(w, 404, "no such category")
		return
	}
	s.hub.broadcast(event{Type: "layout_changed"})
	w.WriteHeader(204)
}

// DELETE /api/categories/{id}: its channels stay, without a category.
func (s *server) deleteCategory(w http.ResponseWriter, r *http.Request, user string) {
	if !s.can(user, PermManageChannels) {
		httpErr(w, 403, errForbidden.Error())
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	tx, err := s.db.Begin()
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	defer tx.Rollback()
	res, err := tx.Exec(`DELETE FROM categories WHERE id = ?`, id)
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		httpErr(w, 404, "no such category")
		return
	}
	// After the channels that already have no category, in their order.
	if _, err := tx.Exec(`UPDATE channels SET category_id = 0,
  position = position + (SELECT COALESCE(MAX(position), 0) + 1 FROM channels WHERE category_id = 0) WHERE category_id = ?`, id); err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	if err := tx.Commit(); err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	s.hub.broadcast(event{Type: "layout_changed"})
	w.WriteHeader(204)
}

// PUT /api/layout {"categories": [ids in order], "channels": [{"id", "categoryId"} in order]}
// Channels left out (ones the mover can't see) keep their place.
func (s *server) setLayout(w http.ResponseWriter, r *http.Request, user string) {
	if !s.can(user, PermManageChannels) {
		httpErr(w, 403, errForbidden.Error())
		return
	}
	var in struct {
		Categories []int64 `json:"categories"`
		Channels   []struct {
			ID         int64 `json:"id"`
			CategoryID int64 `json:"categoryId"`
		} `json:"channels"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 256<<10)).Decode(&in); err != nil {
		httpErr(w, 400, "bad json")
		return
	}
	for _, c := range in.Channels {
		if !s.categoryExists(c.CategoryID) {
			httpErr(w, 400, "no such category")
			return
		}
		if !s.canSee(user, c.ID) {
			httpErr(w, 404, "no such channel")
			return
		}
	}
	tx, err := s.db.Begin()
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	defer tx.Rollback()
	for i, id := range in.Categories {
		if _, err := tx.Exec(`UPDATE categories SET position = ? WHERE id = ?`, i, id); err != nil {
			httpErr(w, 500, err.Error())
			return
		}
	}
	for i, c := range in.Channels {
		if _, err := tx.Exec(`UPDATE channels SET position = ?, category_id = ? WHERE id = ? AND parent_id = 0 AND dm = 0`, i, c.CategoryID, c.ID); err != nil {
			httpErr(w, 500, err.Error())
			return
		}
	}
	if err := tx.Commit(); err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	s.hub.broadcast(event{Type: "layout_changed"})
	w.WriteHeader(204)
}
