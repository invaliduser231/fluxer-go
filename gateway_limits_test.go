package fluxer_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/invaliduser231/fluxer-go"
)

func TestGatewayWaitsForThePacerBeforeConnecting(t *testing.T) {
	srv, _ := setup(t)
	var dials atomic.Int64
	pacer := fluxer.NewPacer(60)
	pacer.Reserve = func(context.Context, string, time.Duration) (time.Duration, error) {
		time.AfterFunc(80*time.Millisecond, func() { dials.Store(int64(srv.Stats().Dials)) })
		return 150 * time.Millisecond, nil
	}
	dials.Store(-1)
	events := make(chan event, 10)
	runSession(t, &fluxer.Session{URL: srv.GatewayURL(), Token: srv.Token, Pacer: pacer,
		Handler: func(name string, data json.RawMessage) { events <- event{name, data} }})
	expect(t, events, "READY")
	if n := dials.Load(); n != 0 {
		t.Errorf("%d connections while waiting for the pacer", n)
	}
}

func TestGatewayHoldsIdentifyAfterStartLimit(t *testing.T) {
	srv, _ := setup(t)
	srv.LimitNextIdentify(300 * time.Millisecond)
	began := time.Now()
	_, events, _ := start(t, srv, srv.Token)
	var r fluxer.RateLimited
	if err := json.Unmarshal(expect(t, events, "RATE_LIMITED").data, &r); err != nil || r.Opcode != 2 || r.RetryAfter != 0.3 {
		t.Errorf("got %+v, %v", r, err)
	}
	expect(t, events, "READY")
	if waited := time.Since(began); waited < 300*time.Millisecond {
		t.Errorf("identified again after %v", waited)
	}
	if st := srv.Stats(); st.Dials != 2 {
		t.Errorf("%d dials", st.Dials)
	}
}

func TestGatewaySurvivesRefusedCommand(t *testing.T) {
	srv, _ := setup(t)
	s, events, done := start(t, srv, srv.Token)
	expect(t, events, "READY")
	waitFor(t, "live session", func() bool { return s.RequestSoundboardSounds(context.Background(), []string{"3"}) == nil })
	expect(t, events, "RESUMED")
	select {
	case err := <-done:
		t.Fatalf("Run stopped: %v", err)
	default:
	}
	if st := srv.Stats(); st.Identifies != 1 || st.Resumes != 1 {
		t.Errorf("got %+v", st)
	}
}

func TestGatewayRejectsLargeCommands(t *testing.T) {
	srv, _ := setup(t)
	s, events, _ := start(t, srv, srv.Token)
	expect(t, events, "READY")
	var err error
	waitFor(t, "live session", func() bool {
		err = s.Send(context.Background(), 14, strings.Repeat("x", 16_384))
		return !errors.Is(err, fluxer.ErrNotConnected)
	})
	if !errors.Is(err, fluxer.ErrCommandTooLarge) {
		t.Errorf("got %v", err)
	}
	if st := srv.Stats(); len(st.Commands) != 0 || st.Dials != 1 {
		t.Errorf("got %+v", st)
	}
}

func TestGatewayRetriesAfterLateIdentify(t *testing.T) {
	var dials atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		ctx := r.Context()
		_ = ws.Write(ctx, websocket.MessageText, []byte(`{"op":10,"d":{"heartbeat_interval":45000}}`))
		if _, _, err := ws.Read(ctx); err != nil {
			return
		}
		if dials.Add(1) == 1 {
			ws.Close(4003, "Not authenticated")
			return
		}
		_ = ws.Write(ctx, websocket.MessageText, []byte(`{"op":0,"s":1,"t":"READY","d":{"session_id":"s1"}}`))
		_, _, _ = ws.Read(ctx)
	}))
	t.Cleanup(srv.Close)
	events := make(chan event, 10)
	runSession(t, &fluxer.Session{URL: "ws" + strings.TrimPrefix(srv.URL, "http"), Token: "1000.secret",
		Handler: func(name string, data json.RawMessage) { events <- event{name, data} }})
	expect(t, events, "READY")
}

func TestIdentifyProperties(t *testing.T) {
	srv, _ := setup(t)
	events := make(chan event, 10)
	runSession(t, &fluxer.Session{URL: srv.GatewayURL(), Token: srv.Token, Flags: fluxer.FlagStageVoiceStates,
		Properties: fluxer.IdentifyProperties{Browser: "mybot", E2EECapable: true, Latitude: "52.5", Longitude: "13.4"},
		Handler:    func(name string, data json.RawMessage) { events <- event{name, data} }})
	expect(t, events, "READY")
	var id struct {
		Flags      int            `json:"flags"`
		Properties map[string]any `json:"properties"`
	}
	if err := json.Unmarshal(srv.Stats().Identify, &id); err != nil {
		t.Fatal(err)
	}
	p := id.Properties
	if id.Flags != 64 || p["os"] == "" || p["browser"] != "mybot" || p["device"] != "fluxer-go" || p["e2ee_capable"] != true || p["latitude"] != "52.5" {
		t.Errorf("got %d %v", id.Flags, p)
	}
	if _, ok := p["mobile"]; ok {
		t.Error("mobile sent although unset")
	}
}
