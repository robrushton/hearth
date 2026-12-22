package main

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestSearch(t *testing.T) {
	s, h := authServer(t)
	owner := register(t, s, h, "Owner")
	member := register(t, s, h, "Member")
	add := func(ch int, author, text string, at int64) {
		if _, err := s.db.Exec(`INSERT INTO messages(channel_id, author, content, created_at) VALUES (?,?,?,?)`, ch, idOf(s, author), text, at); err != nil {
			t.Fatal(err)
		}
	}
	add(1, "Owner", "Movie night on Friday?", 1)
	add(1, "Member", "friday works, which movie", 2)
	add(1, "Member", "100% sure", 3)
	add(2, "Owner", "secret friday plans", 4) // #screenshots, made private below
	_, role := owner.do("POST", "/api/roles", map[string]any{"name": "Staff"})
	owner.do("PUT", "/api/channels/2/access", map[string]any{"private": true, "roles": []int64{int64(role["id"].(float64))}})

	find := func(c *tc, q, channel string) []string {
		t.Helper()
		v := url.Values{"q": {q}}
		if channel != "" {
			v.Set("channel", channel)
		}
		req := httptest.NewRequest("GET", "/api/search?"+v.Encode(), nil)
		req.AddCookie(c.cookie)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var out []Message
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s: %d %s", q, rec.Code, rec.Body.String())
		}
		var got []string
		for _, m := range out {
			got = append(got, m.Content)
		}
		return got
	}
	cases := []struct {
		who   *tc
		q, ch string
		want  string
	}{
		{member, "friday", "", "[friday works, which movie Movie night on Friday?]"}, // newest first, any case, no private channel
		{owner, "friday", "", "[secret friday plans friday works, which movie Movie night on Friday?]"},
		{member, "movie friday", "", "[friday works, which movie Movie night on Friday?]"},
		{member, "night friday", "", "[Movie night on Friday?]"}, // every word must appear
		{member, "from:owner friday", "", "[Movie night on Friday?]"},
		{member, "%", "", "[100% sure]"}, // LIKE wildcards are literal
		{member, "_", "", "[]"},
		{owner, "friday", "2", "[secret friday plans]"},
		{member, "", "", "[]"},
	}
	for _, c := range cases {
		if got := fmt.Sprint(find(c.who, c.q, c.ch)); got != c.want {
			t.Errorf("search %q (channel %q): got %s, want %s", c.q, c.ch, got, c.want)
		}
	}
	req := httptest.NewRequest("GET", "/api/search?q=friday&channel=2", nil)
	req.AddCookie(member.cookie)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 400 {
		t.Errorf("member searched a private channel: %d", rec.Code)
	}
}
