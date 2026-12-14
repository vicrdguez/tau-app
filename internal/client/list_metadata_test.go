package client

import (
	"testing"
	"time"
)

func TestListMetadataCompletePollNeedsNoOpens(t *testing.T) {
	s := sessionHarness(t)
	s.ready()
	s.take("projects").reply([]byte(`{"result":{"items":[{"project":"p"},{"project":"q"}]}}`))
	run, stopped, failed := ConvRef{"p", 1}, ConvRef{"p", 2}, ConvRef{"p", 3}
	other := ConvRef{"q", 1}
	s.WatchHomeModels([]ConvRef{run, other})
	x := s.take("conversations")
	pages := 0
	x.answer(func(r request) wireReply {
		pages++
		if r.body().Project != "p" {
			t.Fatal(r.body())
		}
		switch r.body().Cursor {
		case "":
			return parseWireReply([]byte(`{"result":{"items":[{"conversation":1,"state":"running","model":"provider/family/model"},{"conversation":2,"state":"failed","runFailureReason":"aborted"}],"next":"p2"}}`))
		case "p2":
			if len(s.model.Conversations) != 0 || s.model.HomeModel(run) != "" {
				t.Fatal("partial poll published metadata")
			}
			s.none("open")
			return parseWireReply([]byte(`{"result":{"items":[{"conversation":3,"state":"failed","runFailureReason":"model_error"}]}}`))
		default:
			t.Fatal(r.body())
			return wireReply{}
		}
	})
	s.take("conversations").reply([]byte(`{"result":{"items":[{"conversation":1,"state":"running","model":"other/model"}]}}`))
	if pages != 2 || s.model.HomeModel(run) != "provider/family/model" || s.model.HomeModel(other) != "other/model" ||
		polledState(&s.model, stopped) != Stopped || polledState(&s.model, failed) != Failed {
		t.Errorf("complete polls: pages=%d models=%q,%q stopped=%q failed=%q", pages, s.model.HomeModel(run), s.model.HomeModel(other), polledState(&s.model, stopped), polledState(&s.model, failed))
	}
	if len(s.model.Open) != 0 || s.model.Link.LastReceived.Present || s.model.WriteReady() {
		t.Error("list metadata published live or write authority")
	}
	s.none("open", "history")
}

func TestListMetadataSupersedesLegacyAttempts(t *testing.T) {
	s := sessionHarness(t)
	s.ready()
	s.take("projects").reply([]byte(`{"result":{"items":[{"project":"p"}]}}`))
	run, failed, offscreen := ConvRef{"p", 1}, ConvRef{"p", 2}, ConvRef{"p", 3}
	s.WatchHomeModels([]ConvRef{run})
	poll := func(rows string) {
		t.Helper()
		s.take("conversations").reply([]byte(`{"result":{"items":` + rows + `}}`))
	}
	probe := func(ref ConvRef) *exchange {
		t.Helper()
		x := s.take("open")
		if b := x.req.body(); b.Project != ref.Project || b.Conversation != ref.ID {
			t.Fatalf("open for %+v; want %v", b, ref)
		}
		return x
	}
	const missing = `[{"conversation":1,"state":"running","runFailureReason":"aborted"},
		{"conversation":2,"state":"failed","model":"provider/assigned"},
		{"conversation":3,"state":"running"}]`
	poll(missing)
	// A model on the failure row doesn't answer why it failed. A reason on
	// a running row isn't a failure, and can't answer the model lookup.
	failProbe, modelProbe := probe(failed), probe(run)
	s.none("open")
	failProbe.emit(readResult{value: Stopped})
	modelProbe.emit(readResult{value: ModelID("provider/legacy")})
	if polledState(&s.model, failed) != Stopped || polledState(&s.model, run) != Running || s.model.HomeModel(run) != "provider/legacy" {
		t.Fatal("legacy fallback was lost")
	}

	s.advance(10 * time.Second)
	poll(missing)
	lateModel := probe(run)
	s.none("open") // the unchanged legacy failure stays classified
	s.advance(10 * time.Second)
	poll(`[{"conversation":1,"state":"running","model":"provider/listed"},
		{"conversation":2,"state":"failed","model":"provider/assigned","runFailureReason":"model_error"}]`)
	lateModel.emit(readResult{value: ModelID("provider/stale")})
	if !lateModel.cancelled || s.model.HomeModel(run) != "provider/listed" || polledState(&s.model, failed) != Failed || s.model.HomeModel(offscreen) != "" {
		t.Fatalf("summary did not supersede fallback: model=%q state=%q canceled=%v", s.model.HomeModel(run), polledState(&s.model, failed), lateModel.cancelled)
	}
	s.none("open")

	s.advance(10 * time.Second)
	poll(`[{"conversation":1,"state":"running","model":"provider/new"},
		{"conversation":2,"state":"failed","model":"provider/assigned","runFailureReason":"aborted"}]`)
	if s.model.HomeModel(run) != "provider/new" || polledState(&s.model, failed) != Stopped {
		t.Fatal("changed model or reason did not replace the previous summary")
	}
	s.none("open")

	s.advance(10 * time.Second)
	poll(missing)
	lateFailure, nextModel := probe(failed), probe(run)
	if s.model.HomeModel(run) != "" || polledState(&s.model, failed) != Failed {
		t.Fatal("omitted fields retained an old hint or classification")
	}
	s.advance(10 * time.Second)
	poll(`[{"conversation":1,"state":"running"},{"conversation":2,"state":"failed","runFailureReason":"model_error"}]`)
	lateFailure.emit(readResult{value: Stopped})
	// The running row's observation is unchanged; the reason becoming known
	// cancels only the failure probe.
	if !lateFailure.cancelled || nextModel.cancelled || polledState(&s.model, failed) != Failed {
		t.Fatal("late failure escaped its observation or canceled independent work")
	}
	nextModel.emit(readResult{value: ModelID("provider/current")})
	if s.model.HomeModel(run) != "provider/current" {
		t.Fatal("missing model did not keep its own fallback")
	}
	s.none("open", "history")
}

func TestListMetadataLiveWatchAndDeparture(t *testing.T) {
	s := sessionHarness(t)
	s.ready()
	s.take("projects").reply([]byte(`{"result":{"items":[{"project":"p"}]}}`))
	run, failed := ConvRef{"p", 1}, ConvRef{"p", 2}
	s.take("conversations").reply([]byte(`{"result":{"items":[{"conversation":1,"state":"running","model":"provider/old"},{"conversation":2,"state":"failed","runFailureReason":"model_error"}]}}`))
	s.WatchHomeModels([]ConvRef{run})
	s.none("open")
	s.Show(Peek, run)
	peek := s.take("open")
	peek.frame(t, []byte(`{"ops":[["r",{"conversation":{"id":1},"entries":[],"docs":{"pi.live":{"run":{"taskId":1}},"pi.agent":{"model":{"provider":"provider","modelId":"watched"}}}}]]}`))
	if s.model.HomeModel(run) != "provider/watched" {
		t.Fatal("list model beat a live watch")
	}
	peek.frame(t, []byte(`{"ops":[["s",["docs","pi.agent"],{}]]}`))
	s.Show(Stage, failed)
	stage := s.take("open")
	stage.frame(t, []byte(fm8Open(2, `{"runFailure":{"reason":"model_error"}}`)))
	s.advance(10 * time.Second)
	s.take("conversations").reply([]byte(`{"result":{"items":[{"conversation":1,"state":"running","model":"provider/fresh"},{"conversation":2,"state":"failed","runFailureReason":"aborted"}]}}`))
	if s.model.HomeModel(run) != "" || polledState(&s.model, failed) != Failed {
		t.Fatal("fresh list metadata beat a live watch, including an absent watched model")
	}
	s.none("open")
	s.Show(Peek, ConvRef{})
	stage.emit(streamEnd{})
	if s.model.HomeModel(run) != "provider/fresh" || polledState(&s.model, failed) != Stopped {
		t.Fatalf("watch departure did not reveal the fresh poll: model=%q state=%q", s.model.HomeModel(run), polledState(&s.model, failed))
	}
	s.none("open", "history")
}
