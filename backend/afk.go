package main

import (
	"net/http"
	"strconv"
)

// AFK channel: a voice channel people are moved to after some minutes in
// voice without talking. Each app watches its own person (only it knows when
// they last spoke) and moves itself; the server just holds the setting and
// keeps everyone's microphone off in that channel.

const defaultAFKMinutes = 10

// afkChannel is the AFK voice channel's id, or 0 when there is none.
func (s *server) afkChannel() int64 {
	id, _ := strconv.ParseInt(s.setting("afk_channel", "0"), 10, 64)
	if id == 0 {
		return 0
	}
	if ch, err := s.getChannel(id); err != nil || ch.Kind != "voice" {
		return 0 // deleted since
	}
	return id
}

func (s *server) afkMinutes() int {
	m, err := strconv.Atoi(s.setting("afk_minutes", ""))
	if err != nil || m < 1 {
		return defaultAFKMinutes
	}
	return m
}

// PUT /api/server/afk {"channelId": n (0 = none), "minutes": n}
func (s *server) setAFK(w http.ResponseWriter, r *http.Request, user string) {
	if !s.can(user, PermAdmin) {
		httpErr(w, 403, errForbidden.Error())
		return
	}
	var in struct {
		ChannelID int64 `json:"channelId"`
		Minutes   int   `json:"minutes"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.ChannelID != 0 {
		if ch, err := s.getChannel(in.ChannelID); err != nil || ch.Kind != "voice" {
			httpErr(w, 400, "the AFK channel must be a voice channel")
			return
		}
	}
	if in.Minutes < 1 || in.Minutes > 240 {
		httpErr(w, 400, "minutes must be 1–240")
		return
	}
	old := s.afkChannel()
	for k, v := range map[string]string{"afk_channel": strconv.FormatInt(in.ChannelID, 10), "afk_minutes": strconv.Itoa(in.Minutes)} {
		if _, err := s.db.Exec(`INSERT INTO settings(key, value) VALUES (?, ?)
ON CONFLICT(key) DO UPDATE SET value = excluded.value`, k, v); err != nil {
			httpErr(w, 500, err.Error())
			return
		}
	}
	// Mic rights change for anyone in the old or new AFK channel.
	s.hub.mu.Lock()
	var redo []struct {
		ch   int64
		name string
	}
	for c := range s.hub.clients {
		if c.voice != 0 && (c.voice == old || c.voice == in.ChannelID) {
			redo = append(redo, struct {
				ch   int64
				name string
			}{c.voice, c.name})
		}
	}
	s.hub.mu.Unlock()
	for _, v := range redo {
		go s.lkUpdatePerms(v.ch, v.name)
	}
	s.hub.broadcast(event{Type: "server_updated"})
	w.WriteHeader(204)
}
