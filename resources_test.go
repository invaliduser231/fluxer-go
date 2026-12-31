package fluxer_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/invaliduser231/fluxer-go"
	"github.com/invaliduser231/fluxer-go/fluxertest"
)

func TestSelfAssignableRoles(t *testing.T) {
	srv, c := guildSetup(t)
	g := srv.Guild("3")
	g.Roles = append(g.Roles, fluxer.Role{ID: "40", Name: "Red"})
	srv.AddGuild(g)
	ctx := context.Background()
	out, err := c.SetSelfAssignableRoles(ctx, "3", []fluxer.SelfAssignableRoleSection{{Roles: []fluxer.SelfAssignableRole{{ID: "40"}}, MaxRoles: new(1)}})
	if err != nil || len(out) != 1 || out[0].ID == "" {
		t.Fatalf("got %+v, %v", out, err)
	}
	if body := srv.Requests()[0].Body; body != `{"sections":[{"roles":[{"id":"40"}],"max_roles":1}]}` {
		t.Errorf("sent %s", body)
	}
	if err := c.AddMemberRole(ctx, "3", "@me", "40"); err != nil {
		t.Fatal(err)
	}
	if counts, err := c.RoleMemberCounts(ctx, "3"); err != nil || len(counts) != 1 || counts["40"] != 1 {
		t.Errorf("got %v, %v", counts, err)
	}
	if _, err := c.SetSelfAssignableRoles(ctx, "3", nil); err != nil {
		t.Fatal(err)
	}
	if body := srv.Requests()[len(srv.Requests())-1].Body; body != `{"sections":[]}` {
		t.Errorf("sent %s", body)
	}
}

func TestRolePositionsAndIcons(t *testing.T) {
	srv, c := guildSetup(t)
	ctx := context.Background()
	role, err := c.CreateRole(ctx, "3", fluxer.NewRole{Name: "Art", Icon: "data:image/png;base64,AA=="})
	if err != nil || role.IconURL("https://m.test") == "" {
		t.Fatalf("got %+v, %v", role, err)
	}
	if role, err = c.ModifyRole(ctx, "3", role.ID, fluxer.RoleEdit{Icon: new(""), UnicodeEmoji: new("\U0001F3A8")}); err != nil || role.Icon != "" || role.UnicodeEmoji == "" {
		t.Errorf("got %+v, %v", role, err)
	}
	if err := c.ModifyRolePositions(ctx, "3", []fluxer.RolePosition{{ID: role.ID, Position: 9}}); err != nil {
		t.Fatal(err)
	}
	for _, r := range srv.Guild("3").Roles {
		if r.ID == role.ID && r.Position != 9 {
			t.Errorf("position %d", r.Position)
		}
	}
}

func TestExperiments(t *testing.T) {
	srv, c := setup(t)
	srv.SetExperiment(fluxer.ExperimentFluxerVoice, fluxer.Experiment{Enabled: true, Soundboard: true})
	srv.SetExperiment(fluxer.ExperimentChannelThreads, fluxer.Experiment{Active: true})
	srv.SetExperiment(fluxer.ExperimentVoiceP2P, fluxer.Experiment{MaxParticipants: 4})
	e, err := c.Experiments(context.Background())
	if err != nil || e.PollInterval == 0 || !e.Assignments[fluxer.ExperimentFluxerVoice].Soundboard {
		t.Fatalf("got %+v, %v", e, err)
	}
	for name, on := range map[string]bool{
		fluxer.ExperimentFluxerVoice: true, fluxer.ExperimentChannelThreads: true, fluxer.ExperimentVoiceP2P: false, "unknown": false,
	} {
		if e.On(name) != on {
			t.Errorf("%s: got %v", name, !on)
		}
	}
}

func TestAllReactionsStopsOnError(t *testing.T) {
	srv, c := setup(t)
	srv.Handle("GET /v1/channels/{channel}/messages/{message}/reactions/{emoji}", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("after") != "" {
			fluxertest.WriteError(w, http.StatusForbidden, fluxer.CodeMissingAccess, "no")
			return
		}
		users := make([]fluxer.User, 100)
		for i := range users {
			users[i].ID = strconv.Itoa(1000 + i)
		}
		fluxertest.WriteJSON(w, users)
	})
	n := 0
	for _, err := range c.AllReactions(context.Background(), "1", "2", "x") {
		if err != nil {
			if fluxer.ErrorCode(err) != fluxer.CodeMissingAccess {
				t.Errorf("got %v", err)
			}
			break
		}
		n++
	}
	if n != 100 || srv.Requests()[1].Query.Get("after") != "1099" {
		t.Errorf("got %d users, then %v", n, srv.Requests()[1].Query)
	}
}

func TestLeaveChannel(t *testing.T) {
	srv, c := setup(t)
	srv.Handle("DELETE /v1/channels/{channel}", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	srv.Handle("DELETE /v1/users/@me/guilds/{guild}", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	ctx := context.Background()
	if err := errors.Join(
		c.DeleteChannel(ctx, "1"),
		c.LeaveChannel(ctx, "1", fluxer.LeaveOptions{Silent: true, DeleteMessages: true}),
		c.LeaveGuildAndDeleteMessages(ctx, "3"),
	); err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"", "delete_messages=true&silent=true", "delete_messages=true"} {
		if got := srv.Requests()[i].Query.Encode(); got != want {
			t.Errorf("request %d: got %q, want %q", i, got, want)
		}
	}
}

func TestSearchWhileIndexing(t *testing.T) {
	srv, c := setup(t)
	srv.Handle("GET /v1/channels/{channel}/threads/search", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"code":"SEARCH_INDEX_NOT_READY","message":"wait","documents_indexed":0,"retry_after":2.5}`))
	})
	r, err := c.SearchThreads(context.Background(), "1", fluxer.ThreadSearch{Name: "x"})
	if err != nil || !r.Indexing || r.RetryAfter != 2500*time.Millisecond {
		t.Errorf("got %+v, %v", r, err)
	}
}

func TestJoinedArchivedThreadsPagesByID(t *testing.T) {
	srv, c := setup(t)
	srv.Handle("GET /v1/channels/{channel}/users/@me/threads/archived/private", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"threads":[],"members":[],"has_more":false}`))
	})
	if _, err := c.JoinedArchivedThreads(context.Background(), "1", "77", 10); err != nil {
		t.Fatal(err)
	}
	if q := srv.Requests()[0].Query.Encode(); q != "before=77&limit=10" {
		t.Errorf("query %s", q)
	}
}

func TestCooldownError(t *testing.T) {
	srv, c := setup(t)
	srv.FailOnce("POST /v1/channels/{channel}/messages", http.StatusBadRequest, map[string]any{"code": "SLOWMODE_RATE_LIMITED", "message": "slow", "retry_after": 4, "extra": true})
	_, err := c.SendText(context.Background(), "1", "x")
	var e *fluxer.APIError
	if !errors.As(err, &e) || e.Code != fluxer.CodeSlowmodeRateLimited || e.RetryAfter != 4*time.Second {
		t.Fatalf("got %#v", err)
	}
	var extra struct{ Extra bool }
	if json.Unmarshal(e.Body, &extra) != nil || !extra.Extra {
		t.Errorf("body %s", e.Body)
	}
}

func TestRateLimitScope(t *testing.T) {
	srv, c := setup(t)
	c.MaxRetries = 0
	srv.Handle("GET /v1/limited", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-RateLimit-Scope", "shared")
		w.Header().Set("Retry-After", "3")
		fluxertest.WriteError(w, http.StatusTooManyRequests, fluxer.CodeRateLimited, "slow down")
	})
	var e *fluxer.APIError
	if err := c.Do(context.Background(), http.MethodGet, "/limited", nil, nil); !errors.As(err, &e) || e.Scope != "shared" || e.RetryAfter != 3*time.Second {
		t.Errorf("got %#v", err)
	}
}

func TestGlobalLimitSkipsWebhookToken(t *testing.T) {
	srv, c := guildSetup(t)
	c.MaxRetries = 0
	hook, err := c.CreateWebhook(context.Background(), "20", "hook", "")
	if err != nil {
		t.Fatal(err)
	}
	srv.FailOnce("GET /v1/guilds/{guild}", http.StatusTooManyRequests, map[string]any{"code": "RATE_LIMITED", "global": true, "retry_after": 30})
	if _, err := c.Guild(context.Background(), "3"); fluxer.ErrorCode(err) != fluxer.CodeRateLimited {
		t.Fatalf("got %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := c.ExecuteWebhook(ctx, *hook, "", fluxer.WebhookMessage{MessageSend: fluxer.MessageSend{Content: "x"}}, nil); err != nil {
		t.Errorf("the webhook waited: %v", err)
	}
	short, stop := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer stop()
	if _, err := c.Guild(short, "3"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("the bot route did not wait: %v", err)
	}
}

func TestUploadRetriesAndAborts(t *testing.T) {
	srv, c := setup(t)
	c.MaxRetries = 1
	var puts atomic.Int32
	fail := int32(1)
	storage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if puts.Add(1) <= atomic.LoadInt32(&fail) {
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	t.Cleanup(storage.Close)
	srv.Handle("POST /v1/channels/{channel}/attachments", func(w http.ResponseWriter, r *http.Request) {
		fluxertest.WriteJSON(w, map[string]any{"attachments": []fluxer.UploadPlan{{
			Filename: "a.bin", FileSize: 3, UploadFilename: "up", UploadMode: "multipart", UploadID: "mp", PartSize: 3,
			Parts: []fluxer.UploadPart{{PartNumber: 1, UploadURL: storage.URL}},
		}}})
	})
	srv.Handle("POST /v1/channels/{channel}/attachments/complete", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"uploads":[]}`)) })
	srv.Handle("POST /v1/channels/{channel}/attachments/abort", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	files := []fluxer.File{{Name: "a.bin", Data: []byte("abc")}}
	last := func() fluxertest.Request { return srv.Requests()[len(srv.Requests())-1] }
	if _, err := c.Upload(context.Background(), "20", files); err != nil || !strings.HasSuffix(last().Path, "/complete") {
		t.Fatalf("got %v after %s", err, last().Path)
	}
	puts.Store(0)
	atomic.StoreInt32(&fail, 100)
	if _, err := c.Upload(context.Background(), "20", files); err == nil {
		t.Fatal("the upload succeeded")
	}
	if r := last(); !strings.HasSuffix(r.Path, "/abort") || r.Body != `{"uploads":[{"upload_filename":"up","upload_id":"mp"}]}` {
		t.Errorf("last request %s %s", r.Path, r.Body)
	}
}

func TestOpenMediaKeepsTokenOnTheAPI(t *testing.T) {
	srv, c := setup(t)
	srv.Handle("GET /v1/channels/{channel}/attachments/{attachment}/{file}", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("mid " + r.URL.Query().Get("mid")))
	})
	var auth atomic.Value
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth.Store(r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(other.Close)
	body, err := c.OpenMedia(context.Background(), srv.API()+"/channels/1/attachments/2/a.png?mid=9")
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	if data, _ := io.ReadAll(body); string(data) != "mid 9" {
		t.Errorf("got %s", data)
	}
	if _, err := c.OpenMedia(context.Background(), other.URL+"/v1/channels/1/attachments/2/a.png"); fluxer.ErrorCode(err) != "NOT_FOUND" {
		t.Errorf("got %v", err)
	}
	if auth.Load() != "" {
		t.Errorf("sent the token to another host: %v", auth.Load())
	}
}

func TestCreatePostWithPoll(t *testing.T) {
	srv, c := setup(t)
	srv.Handle("POST /v1/channels/{channel}/threads", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":"5","type":11,"name":"Vote","message":{"id":"5","content":""}}`))
	})
	poll := &fluxer.NewPoll{Question: fluxer.PollQuestion{Text: "?"}}
	post, err := c.CreatePost(context.Background(), "1", fluxer.NewPost{Name: "Vote", Message: fluxer.PostMessage{Poll: poll.AddAnswer("a", nil)}})
	if err != nil || post.Message.ID != "5" {
		t.Fatalf("got %+v, %v", post, err)
	}
	if body := srv.Requests()[0].Body; body != `{"name":"Vote","message":{"poll":{"question":{"text":"?"},"answers":[{"poll_media":{"text":"a"}}]}}}` {
		t.Errorf("sent %s", body)
	}
}

func TestCreatePostFilesDescribesAttachments(t *testing.T) {
	srv, c := setup(t)
	var payload string
	srv.Handle("POST /v1/channels/{channel}/threads", func(w http.ResponseWriter, r *http.Request) {
		payload = r.FormValue("payload_json")
		_, _ = w.Write([]byte(`{"id":"5"}`))
	})
	files := []fluxer.File{{Name: "a.png", Title: "Art", Flags: fluxer.AttachmentSpoiler, Data: []byte("x")}}
	if _, err := c.CreatePostFiles(context.Background(), "1", fluxer.NewPost{Name: "Post", Message: fluxer.PostMessage{Content: "hi"}}, files); err != nil {
		t.Fatal(err)
	}
	if payload != `{"message":{"attachments":[{"id":0,"filename":"a.png","title":"Art","flags":8}],"content":"hi"},"name":"Post"}` {
		t.Errorf("sent %s", payload)
	}
}

func TestSoundSource(t *testing.T) {
	srv, c := setup(t)
	srv.Handle("GET /v1/soundboard-sounds/{sound}/guild/{guild}", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"id":"` + r.PathValue("guild") + `","name":"Home","icon":null,"features":["VERIFIED"]}`))
	})
	if s, err := c.SoundSource(context.Background(), "3", "9"); err != nil || s.ID != "3" || srv.Requests()[0].Path != "/v1/soundboard-sounds/9/guild/3" {
		t.Errorf("got %+v, %v", s, err)
	}
}

func TestModeratesStage(t *testing.T) {
	for p, want := range map[fluxer.Permissions]bool{
		fluxer.PermModerateStage: true, fluxer.PermAdministrator: true, fluxer.PermMuteMembers: false,
		fluxer.PermManageChannels | fluxer.PermMuteMembers | fluxer.PermMoveMembers: true,
		fluxer.PermManageChannels | fluxer.PermMuteMembers:                          false,
	} {
		if got := p.ModeratesStage(); got != want {
			t.Errorf("%s: got %v", p, got)
		}
	}
}
