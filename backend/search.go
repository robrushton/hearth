package main

import (
	"net/http"
	"strconv"
	"strings"
)

const maxSearchResults = 50

// searchQuery is a parsed search: words that must all appear in the message,
// and optionally "from:name" (or "from:name#12", with an account id) to limit
// it to one author.
type searchQuery struct {
	words []string
	from  string
}

func parseSearch(q string) searchQuery {
	var sq searchQuery
	for _, f := range strings.Fields(q) {
		if strings.HasPrefix(strings.ToLower(f), "from:") && len(f) > 5 {
			sq.from = f[5:]
			continue
		}
		if len(sq.words) < 8 {
			sq.words = append(sq.words, f)
		}
	}
	return sq
}

// likeEscape makes s match literally inside LIKE '%...%' ESCAPE '\'.
func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// search finds messages in the text channels user can see (or just one of
// them, with ?channel=), newest first. "from:ada" matches the display name
// "ada" or one starting with "ada " (like "Ada Lovelace"), ignoring case.
func (s *server) search(w http.ResponseWriter, r *http.Request, user string) {
	sq := parseSearch(r.URL.Query().Get("q"))
	if len(sq.words) == 0 && sq.from == "" {
		writeJSON(w, 200, []Message{})
		return
	}
	var ids []int64
	if c := r.URL.Query().Get("channel"); c != "" {
		id, err := strconv.ParseInt(c, 10, 64)
		if err != nil || !s.canSee(user, id) {
			httpErr(w, 400, "bad channel id")
			return
		}
		ids = []int64{id}
	} else {
		rows, err := s.db.Query(`SELECT id FROM channels WHERE kind = 'text'`)
		if err != nil {
			httpErr(w, 500, err.Error())
			return
		}
		for rows.Next() {
			var id int64
			if rows.Scan(&id) == nil && s.canSee(user, id) {
				ids = append(ids, id)
			}
		}
		rows.Close()
	}
	if len(ids) == 0 {
		writeJSON(w, 200, []Message{})
		return
	}
	var b strings.Builder
	args := []any{}
	b.WriteString("WHERE m.channel_id IN (")
	for i, id := range ids {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString("?")
		args = append(args, id)
	}
	b.WriteString(")")
	for _, word := range sq.words {
		b.WriteString(` AND (m.content LIKE ? ESCAPE '\' OR f.name LIKE ? ESCAPE '\')`)
		pattern := "%" + likeEscape(word) + "%"
		args = append(args, pattern, pattern)
	}
	if sq.from != "" {
		name, id, _ := strings.Cut(sq.from, "#")
		b.WriteString(` AND m.author IN (SELECT uid FROM (SELECT uid, name FROM users UNION ALL SELECT uid, name FROM former_members)
  WHERE (? = '' OR uid = ?) AND (name LIKE ? ESCAPE '\' OR name LIKE ? ESCAPE '\'))`)
		args = append(args, id, id, likeEscape(name), likeEscape(name)+" %")
	}
	b.WriteString(" ORDER BY m.created_at DESC, m.id DESC LIMIT " + strconv.Itoa(maxSearchResults))
	out, err := s.queryMessages(b.String(), args...)
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, out)
}
