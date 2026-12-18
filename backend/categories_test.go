package main

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

// getJSON GETs path and decodes the response (any JSON shape) into v.
func (c *tc) getJSON(path string, v any) int {
	req := httptest.NewRequest("GET", path, nil)
	if c.cookie != nil {
		req.AddCookie(c.cookie)
	}
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, req)
	_ = json.Unmarshal(rec.Body.Bytes(), v)
	return rec.Code
}

func TestCategoriesAndLayout(t *testing.T) {
	s, h := authServer(t)
	admin := register(t, s, h, "Admin")
	bob := register(t, s, h, "Bob")

	order := func() string {
		var out []Channel
		if code := admin.getJSON("/api/channels", &out); code != 200 {
			t.Fatalf("list: %d", code)
		}
		str := ""
		for _, c := range out {
			str += fmt.Sprintf("%d:%d ", c.CategoryID, c.ID)
		}
		return str
	}
	if code, _ := bob.do("POST", "/api/categories", map[string]string{"name": "Games"}); code != 403 {
		t.Fatalf("member creates category: %d, want 403", code)
	}
	code, cat := admin.do("POST", "/api/categories", map[string]string{"name": "Games"})
	if code != 201 {
		t.Fatalf("create: %d", code)
	}
	games := int64(cat["id"].(float64))

	// New channels go last in their category.
	code, ch := admin.do("POST", "/api/channels", map[string]any{"name": "Raid", "kind": "voice", "categoryId": games})
	if code != 201 || int64(ch["categoryId"].(float64)) != games {
		t.Fatalf("create channel in category: %d %v", code, ch)
	}
	raid := int64(ch["id"].(float64))
	if code, _ := admin.do("POST", "/api/channels", map[string]any{"name": "x", "kind": "text", "categoryId": 999}); code != 400 {
		t.Fatalf("unknown category: %d, want 400", code)
	}

	// Rearrange: Raid first with no category, then general into Games.
	layout := map[string]any{
		"categories": []int64{games},
		"channels": []map[string]int64{
			{"id": raid, "categoryId": 0}, {"id": 2, "categoryId": 0},
			{"id": 1, "categoryId": games}, {"id": 3, "categoryId": games}, {"id": 4, "categoryId": games},
		},
	}
	if code, _ := bob.do("PUT", "/api/layout", layout); code != 403 {
		t.Fatalf("member layout: %d, want 403", code)
	}
	if code, _ := admin.do("PUT", "/api/layout", layout); code != 204 {
		t.Fatalf("layout: %d", code)
	}
	want := fmt.Sprintf("0:%d 0:2 %d:1 %d:3 %d:4 ", raid, games, games, games)
	if got := order(); got != want {
		t.Fatalf("order = %q, want %q", got, want)
	}

	// Rename, then delete: its channels move to no category, after the others.
	if code, _ := admin.do("PATCH", fmt.Sprintf("/api/categories/%d", games), map[string]string{"name": "  "}); code != 400 {
		t.Fatalf("blank rename: %d", code)
	}
	if code, _ := admin.do("PATCH", fmt.Sprintf("/api/categories/%d", games), map[string]string{"name": "Gaming"}); code != 204 {
		t.Fatalf("rename: %d", code)
	}
	if code, _ := admin.do("DELETE", fmt.Sprintf("/api/categories/%d", games), nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	want = fmt.Sprintf("0:%d 0:2 0:1 0:3 0:4 ", raid)
	if got := order(); got != want {
		t.Fatalf("after delete = %q, want %q", got, want)
	}
}

func TestStarterChannelsGetCategories(t *testing.T) {
	db, err := openDB(filepath.Join(t.TempDir(), "chat.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query(`SELECT c.name, k.name FROM channels c JOIN categories k ON k.id = c.category_id ORDER BY k.position`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := ""
	for rows.Next() {
		var ch, cat string
		rows.Scan(&ch, &cat)
		got += ch + " in " + cat + "; "
	}
	if got != "general in Text channels; General in Voice channels; " {
		t.Fatalf("starter layout: %q", got)
	}
}
