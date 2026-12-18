package main

import (
	"context"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/livekit/protocol/auth"
	"github.com/livekit/protocol/livekit"
	"github.com/twitchtv/twirp"
)

// publishSources lists what a user may send in a voice channel: their
// microphone with Speak (not when server-muted or in the AFK channel), their
// screen (and its audio) and webcam with Stream.
func (s *server) publishSources(user string, channelID int64) []livekit.TrackSource {
	var out []livekit.TrackSource
	if s.can(user, PermSpeak) && !s.serverMuted(user) && channelID != s.afkChannel() {
		out = append(out, livekit.TrackSource_MICROPHONE)
	}
	if s.can(user, PermStream) {
		out = append(out, livekit.TrackSource_SCREEN_SHARE, livekit.TrackSource_SCREEN_SHARE_AUDIO, livekit.TrackSource_CAMERA)
	}
	return out
}

func (s *server) voiceGrant(user string, channelID int64) *auth.VideoGrant {
	g := &auth.VideoGrant{RoomJoin: true, Room: roomName(channelID)}
	g.SetCanSubscribe(true)
	g.SetCanPublishData(true)
	if src := s.publishSources(user, channelID); len(src) > 0 {
		g.SetCanPublish(true)
		g.SetCanPublishSources(src)
	} else {
		g.SetCanPublish(false) // an empty source list would mean "anything"
	}
	return g
}

// lkAPIURL is LiveKit's HTTP address for server-side calls, derived from the
// client URL unless LIVEKIT_API_URL is set.
func (s *server) lkAPIURL() string {
	if s.cfg.LiveKitAPIURL != "" {
		return s.cfg.LiveKitAPIURL
	}
	u := s.cfg.LiveKitURL
	u = strings.Replace(u, "wss://", "https://", 1)
	return strings.Replace(u, "ws://", "http://", 1)
}

func (s *server) lkCall(room string, call func(ctx context.Context, rs livekit.RoomService) error) {
	at := auth.NewAccessToken(s.cfg.LiveKitKey, s.cfg.LiveKitSecret)
	at.SetVideoGrant(&auth.VideoGrant{RoomAdmin: true, Room: room}).SetValidFor(time.Minute)
	tok, err := at.ToJWT()
	if err != nil {
		log.Printf("livekit token: %v", err)
		return
	}
	h := http.Header{}
	h.Set("Authorization", "Bearer "+tok)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ctx, err = twirp.WithHTTPRequestHeaders(ctx, h)
	if err != nil {
		return
	}
	rs := livekit.NewRoomServiceProtobufClient(s.lkAPIURL(), &http.Client{Timeout: 5 * time.Second})
	if err := call(ctx, rs); err != nil && !strings.Contains(err.Error(), "not found") {
		log.Printf("livekit %s: %v", room, err)
	}
}

// lkRemove disconnects user from a voice channel's call.
func (s *server) lkRemove(channelID int64, user string) {
	s.lkCall(roomName(channelID), func(ctx context.Context, rs livekit.RoomService) error {
		_, err := rs.RemoveParticipant(ctx, &livekit.RoomParticipantIdentity{Room: roomName(channelID), Identity: user})
		return err
	})
}

// lkUpdatePerms applies user's current Speak/Stream rights to their live
// call; LiveKit stops any track they may no longer send.
func (s *server) lkUpdatePerms(channelID int64, user string) {
	src := s.publishSources(user, channelID)
	s.lkCall(roomName(channelID), func(ctx context.Context, rs livekit.RoomService) error {
		_, err := rs.UpdateParticipant(ctx, &livekit.UpdateParticipantRequest{
			Room:     roomName(channelID),
			Identity: user,
			Permission: &livekit.ParticipantPermission{
				CanSubscribe:      true,
				CanPublish:        len(src) > 0,
				CanPublishData:    true,
				CanPublishSources: src,
			},
		})
		return err
	})
}
