package runtime

import (
	"context"
	"iter"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/zero-agentic/harness/agent"
	"github.com/zero-agentic/harness/ai"
	"github.com/zero-agentic/harness/compaction"
	"github.com/zero-agentic/harness/extensions"
	"github.com/zero-agentic/harness/session"
	"github.com/zero-agentic/harness/usage"
)

// screenHooks are a fake app whose screen tool returns 30,000 characters,
// so that old results are cleared and a summary has something to take.
func screenHooks(more ...Extension) Hooks[app] {
	screen := toolsExtension(tool("screen", func() agent.AgentToolResult { return agent.TextResult(strings.Repeat("a screen ", 3_334)) }))
	return (&fake{extra: append([]Extension{screen}, more...)}).hooks()
}

// compactingModel is a model of an 80,000-token window whose seventh answer
// fills it; summary is its answer to the summary's request.
func compactingModel(summary turn) *model {
	var turns []turn
	for i := range 7 {
		t := call("s"+string(rune('1'+i)), "screen")
		if i == 6 {
			t = withUsage(t, ai.Usage{Input: 70_000})
		}
		turns = append(turns, t)
	}
	return newModel(append(turns, summary, call("f", "finish"))...)
}

func withUsage(t turn, u ai.Usage) turn {
	return func(ctx context.Context) (ai.AssistantMessage, error) {
		m, err := t(ctx)
		m.Usage = u
		return m, err
	}
}

func compactingRequest() Request {
	r := request()
	r.Config.Model = ai.Model{Provider: "test", ID: "one", ContextWindow: 80_000,
		Cost: &ai.ModelCost{ModelCostRates: ai.ModelCostRates{Input: 1, Output: 1}}}
	r.Config.Limits = Limits{Steps: 100, Time: 5 * time.Minute, Cost: 10}
	return r
}

// A context near the window is summarized before the next request; what the
// summary used counts in the status, the stretch and the usage log, live
// and after a restore.
func TestAutomaticCompaction(t *testing.T) {
	m := compactingModel(withUsage(say("## Goal\nLook at screens."), ai.Usage{Input: 1_234, Output: 66}))
	o := options(t, m)
	o.Usage = usage.Open(filepath.Join(t.TempDir(), "usage.json"), nil)
	s := New(t.Context(), o, compactingRequest(), screenHooks(), app{})
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	st := ended(t, s)
	if st.End != Done || len(st.Compactions) != 1 || st.Compactions[0].Reason != agent.CompactThreshold || st.Compactions[0].Tokens != 1_300 {
		t.Fatalf("status %+v", st)
	}
	sent := m.sent()
	if len(sent) != 9 || !strings.Contains(texts(sent[8].Messages)[0], "## Goal\nLook at screens.") {
		t.Fatalf("%d requests; the last begins %q", len(sent), texts(sent[len(sent)-1].Messages))
	}
	if st.Context.Estimated || st.Compacting != nil {
		t.Errorf("context %+v, compacting %+v", st.Context, st.Compacting)
	}
	var want int64 = 1_300 + 70_000 + 7*10
	if st.Tokens != want || st.Stretches[0].Tokens != want || st.Cost != float64(want)/1e6 {
		t.Errorf("tokens %d, stretch %d, cost %v; want %d", st.Tokens, st.Stretches[0].Tokens, st.Cost, want)
	}
	var logged int64
	for _, r := range o.Usage.Rows("") {
		logged += r.Input + r.Output
	}
	if logged != want {
		t.Errorf("usage log %d, want %d", logged, want)
	}
	r, err := Restore(t.Context(), o, s.Path(), func(session.Outline, *Status[app]) (Hooks[app], error) { return screenHooks(), nil })
	if err != nil {
		t.Fatal(err)
	}
	if rs := r.Status(); rs.Tokens != want || rs.Cost != st.Cost || len(rs.Compactions) != 1 || rs.Compactions[0].Tokens != 1_300 {
		t.Errorf("restored %+v", rs)
	}
}

// A summary that failed is not applied, and the stretch goes on; what it
// used counts the same live and after a restore.
func TestFailedCompactionCounts(t *testing.T) {
	cut := func(ctx context.Context) (ai.AssistantMessage, error) {
		return ai.AssistantMessage{Content: ai.Contents{ai.TextContent{Text: "## Goal"}}, StopReason: ai.StopReasonLength,
			Usage: ai.Usage{Input: 1_234, Output: 66}}, nil
	}
	m := compactingModel(cut)
	o := options(t, m)
	s := New(t.Context(), o, compactingRequest(), screenHooks(), app{})
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	st := ended(t, s)
	if st.End != Done || len(st.Compactions) != 0 || st.CompactFailed == "" || st.CompactFailedAt.IsZero() {
		t.Fatalf("status %+v", st)
	}
	if want := int64(1_300 + 70_000 + 7*10); st.Tokens != want {
		t.Errorf("tokens %d, want %d", st.Tokens, want)
	}
	r, err := Restore(t.Context(), o, s.Path(), func(session.Outline, *Status[app]) (Hooks[app], error) { return screenHooks(), nil })
	if err != nil {
		t.Fatal(err)
	}
	if rs := r.Status(); rs.Tokens != st.Tokens || rs.Cost != st.Cost {
		t.Errorf("restored tokens %d, cost %v; live %d, %v", rs.Tokens, rs.Cost, st.Tokens, st.Cost)
	}
}

// A long conversation goes on in a window of any size, also one that is not
// known or is smaller than said, and past a result that fills most of it.
func TestCompactionInEveryWindow(t *testing.T) {
	const steps = 60
	for _, tt := range []struct {
		name         string
		said, window int
		// refused is how often the model may refuse a request for its
		// length, and summaries how many there may be.
		refused, summaries int
	}{
		{"8,000", 8_000, 8_000, 1, 14},
		{"16,000", 16_000, 16_000, 1, 7},
		{"32,000", 32_000, 32_000, 1, 4},
		{"40,000", 40_000, 40_000, 1, 4},
		{"200,000", 200_000, 200_000, 0, 1},
		{"unknown", 0, 32_000, 2, 3},
		{"less than said", 200_000, 32_000, 2, 3},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var refused, answers int
			o := options(t, nil)
			o.Stream = func(ctx context.Context, _ ai.Model, c ai.Context, _ ai.Options) iter.Seq[ai.AssistantMessageEvent] {
				for i, m := range c.Messages {
					if a, ok := m.(ai.AssistantMessage); ok {
						a.Usage = ai.Usage{}
						c.Messages[i] = a
					}
				}
				input := ai.EstimateContext(c)
				if input > int64(tt.window) {
					refused++
					return ai.EventsOf(ctx, ai.Answer{}, &ai.APIError{Kind: ai.ErrOverflow, Message: "prompt is too long"})
				}
				next := say(strings.Repeat("goal", 300))
				if len(c.Tools) > 0 {
					answers++
					name := "page"
					switch answers {
					case steps / 2:
						name = "book"
					case steps:
						name = "finish"
					}
					next = call("c"+strconv.Itoa(answers), name)
				}
				m, err := withUsage(next, ai.Usage{Input: input})(ctx)
				return ai.EventsOf(ctx, ai.Answer{Message: m}, err)
			}
			h := (&fake{extra: []Extension{toolsExtension(
				tool("page", func() agent.AgentToolResult { return agent.TextResult(strings.Repeat("page", 1_000)) }),
				tool("book", func() agent.AgentToolResult { return agent.TextResult(strings.Repeat("book", tt.window*3/4)) }),
			)}}).hooks()
			r := compactingRequest()
			r.Config.Model.ContextWindow = tt.said
			s := New(t.Context(), o, r, h, app{})
			if err := s.Start(); err != nil {
				t.Fatal(err)
			}
			st := ended(t, s)
			if st.End != Done || answers != steps {
				t.Fatalf("ended %s after %d answers: %s", st.End, answers, st.Summary)
			}
			if refused > tt.refused || len(st.Compactions) > tt.summaries {
				t.Errorf("%d summaries, %d requests refused", len(st.Compactions), refused)
			}
		})
	}
}

// A request the model could not read for its length is summarized, then
// goes again.
func TestCompactionOnOverflow(t *testing.T) {
	var turns []turn
	for i := range 7 {
		turns = append(turns, call("s"+string(rune('1'+i)), "screen"))
	}
	over := func(context.Context) (ai.AssistantMessage, error) {
		return ai.AssistantMessage{}, &ai.APIError{Kind: ai.ErrOverflow, Message: "prompt is too long"}
	}
	m := newModel(append(turns, over, say("## Goal\nLook at screens."), call("f", "finish"))...)
	s := New(t.Context(), options(t, m), compactingRequest(), screenHooks(), app{})
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	st := ended(t, s)
	if st.End != Done || len(st.Compactions) != 1 || st.Compactions[0].Reason != agent.CompactOverflow {
		t.Fatalf("status %+v", st)
	}
	sent := m.sent()
	if len(sent) != 10 || !strings.Contains(texts(sent[9].Messages)[0], "## Goal\nLook at screens.") ||
		len(sent[9].Messages) >= len(sent[7].Messages) {
		t.Fatalf("%d requests; the last begins %q", len(sent), texts(sent[len(sent)-1].Messages))
	}
}

// Stopped while it writes a summary, the stretch keeps none.
func TestStopDuringCompaction(t *testing.T) {
	never := make(chan struct{})
	m := compactingModel(after(never, say("never")))
	s := New(t.Context(), options(t, m), compactingRequest(), screenHooks(), app{})
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return s.Status().Compacting != nil })
	s.Stop()
	st := ended(t, s)
	if st.End != Stopped || len(st.Compactions) != 0 || st.CompactFailed != "" {
		t.Fatalf("status %+v", st)
	}
	l, err := session.Load(s.Path(), nil)
	if err != nil || l.Snapshot.Compaction != nil {
		t.Fatalf("loaded %+v, %v", l.Snapshot.Compaction, err)
	}
}

// Compact summarizes before the next request, whatever the size; the
// context is then estimated until the next answer.
func TestManualCompaction(t *testing.T) {
	release, finish := make(chan struct{}), make(chan struct{})
	m := newModel(call("s1", "screen"), call("s2", "screen"), after(release, call("s3", "screen")), say("## Goal\nManual."),
		after(finish, call("f", "finish")))
	s := New(t.Context(), options(t, m), compactingRequest(), screenHooks(), app{})
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return len(m.sent()) == 3 })
	s.Compact(extensions.CompactOptions{})
	close(release)
	eventually(t, func() bool { return len(m.sent()) == 5 })
	if st := s.Status(); len(st.Compactions) != 1 || st.Compactions[0].Reason != agent.CompactManual ||
		!st.Context.Estimated || st.Context.Tokens == 0 {
		t.Fatalf("after the summary: compactions %+v, context %+v", st.Compactions, st.Context)
	}
	close(finish)
	if st := ended(t, s); st.End != Done || st.Context.Estimated {
		t.Fatalf("status %+v", st)
	}
}

// The app says for each model when its conversations are compacted.
func TestCompactionSettings(t *testing.T) {
	for _, tt := range []struct {
		name     string
		settings compaction.Settings
		want     int
	}{
		{"a larger reserve", compaction.Settings{Enabled: true, ReserveTokens: 60_000, KeepRecentTokens: 1_000}, 1},
		{"turned off", compaction.Settings{ReserveTokens: 60_000, KeepRecentTokens: 1_000}, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			turns := []turn{call("s1", "screen"), withUsage(call("s2", "screen"), ai.Usage{Input: 25_000})}
			if tt.want > 0 {
				turns = append(turns, say("## Goal\nLook at screens."))
			}
			o := options(t, newModel(append(turns, call("f", "finish"))...))
			var asked []string
			o.CompactionSettings = func(m ai.Model) compaction.Settings {
				asked = append(asked, m.ID)
				return tt.settings
			}
			s := New(t.Context(), o, compactingRequest(), screenHooks(), app{})
			if err := s.Start(); err != nil {
				t.Fatal(err)
			}
			if st := ended(t, s); st.End != Done || len(st.Compactions) != tt.want || len(asked) == 0 || asked[0] != "one" {
				t.Fatalf("%d summaries, settings asked for %q, status %+v", len(st.Compactions), asked, st)
			}
		})
	}
}

// An extension cancels a summary or makes it, and hears how it went.
func TestExtensionCompacts(t *testing.T) {
	failed := withUsage(call("x", "screen"), ai.Usage{Input: 100})
	for _, tt := range []struct {
		name   string
		result *extensions.SessionBeforeCompactResult
		turns  []turn
		want   []string
		begins string
		failed bool
	}{
		{"cancelled", &extensions.SessionBeforeCompactResult{Cancel: true}, nil,
			[]string{"before threshold", "failed threshold, aborted"}, "Begin.", false},
		{"made", &extensions.SessionBeforeCompactResult{Compaction: &agent.Compaction{Summary: "## Mine", Model: ai.Model{Provider: "test", ID: "cheap"},
			Usage: ai.Usage{Input: 500}}}, nil, []string{"before threshold", "compacted threshold by an extension"}, "## Mine", false},
		{"kept from a message there is not", &extensions.SessionBeforeCompactResult{Compaction: &agent.Compaction{Summary: "## Mine", FirstKept: "m999"}}, nil,
			[]string{"before threshold", "failed threshold: " + agent.ErrNoFirstKept.Error()}, "Begin.", true},
		{"left to the model", nil, []turn{say("## Goal")}, []string{"before threshold", "compacted threshold"}, "## Goal", false},
		{"left to a model that fails", nil, []turn{failed},
			[]string{"before threshold", "failed threshold: compaction: summarization failed: the model called a tool"}, "Begin.", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var heard []string
			hear := Extension{Path: "summaries", Extension: func(api *extensions.API) {
				api.OnSessionBeforeCompact(func(_ extensions.Context, e extensions.SessionBeforeCompactEvent) (*extensions.SessionBeforeCompactResult, error) {
					heard = append(heard, "before "+string(e.Request.Reason))
					if !slices.Contains(e.Request.IDs, e.FirstKept) || e.TokensBefore < 70_000 {
						t.Errorf("told of a summary up to %q of %d tokens", e.FirstKept, e.TokensBefore)
					}
					return tt.result, nil
				})
				api.OnSessionCompact(func(_ extensions.Context, e extensions.SessionCompactEvent) error {
					said := "compacted " + string(e.Reason)
					if e.FromExtension {
						said += " by an extension"
					}
					heard = append(heard, said)
					return nil
				})
				api.OnSessionCompactFailed(func(_ extensions.Context, e extensions.SessionCompactFailedEvent) error {
					said := "failed " + string(e.Reason)
					if e.Aborted {
						said += ", aborted"
					} else {
						said += ": " + e.ErrorMessage
					}
					heard = append(heard, said)
					return nil
				})
			}}
			var turns []turn
			for i := range 6 {
				turns = append(turns, call("s"+strconv.Itoa(i), "screen"))
			}
			turns = append(turns, withUsage(call("s6", "screen"), ai.Usage{Input: 70_000}))
			m := newModel(append(append(turns, tt.turns...), call("f", "finish"))...)
			s := New(t.Context(), options(t, m), compactingRequest(), screenHooks(hear), app{})
			if err := s.Start(); err != nil {
				t.Fatal(err)
			}
			st := ended(t, s)
			if st.End != Done || st.Compacting != nil || (st.CompactFailed != "") != tt.failed {
				t.Fatalf("status %+v", st)
			}
			if !slices.Equal(heard, tt.want) {
				t.Errorf("heard %q, want %q", heard, tt.want)
			}
			sent := m.sent()
			if first := texts(sent[len(sent)-1].Messages)[0]; !strings.Contains(first, tt.begins) {
				t.Errorf("the last request begins %q, want %q", first, tt.begins)
			}
		})
	}
}

// Who asks for a summary gives it instructions of its own and hears how it
// went.
func TestCompactOptions(t *testing.T) {
	for _, tt := range []struct {
		name  string
		steps int
		turns []turn
		want  string
	}{
		{"compacted", 3, []turn{say("## Goal")}, "## Goal"},
		{"nothing to compact", 1, nil, ErrNothingToCompact.Error()},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var turns []turn
			release := make(chan struct{})
			for i := range tt.steps {
				turns = append(turns, call("s"+strconv.Itoa(i), "screen"))
			}
			turns[tt.steps-1] = after(release, turns[tt.steps-1])
			m := newModel(append(append(turns, tt.turns...), call("f", "finish"))...)
			h := screenHooks()
			stretch := h.Stretch
			h.Stretch = func(ctx context.Context, st StretchStart) (StretchHooks, error) {
				sh, err := stretch(ctx, st)
				sh.CompactionInstructions = "What was seen."
				return sh, err
			}
			s := New(t.Context(), options(t, m), compactingRequest(), h, app{})
			if err := s.Start(); err != nil {
				t.Fatal(err)
			}
			eventually(t, func() bool { return len(m.sent()) == tt.steps })
			heard := make(chan string, 1)
			s.Compact(extensions.CompactOptions{CustomInstructions: "What was paid.",
				OnComplete: func(c agent.Compaction) { heard <- c.Summary }, OnError: func(err error) { heard <- err.Error() }})
			close(release)
			if st := ended(t, s); st.End != Done {
				t.Fatalf("status %+v", st)
			}
			if got := <-heard; got != tt.want {
				t.Errorf("heard %q, want %q", got, tt.want)
			}
			if len(tt.turns) > 0 {
				if prompt := texts(m.sent()[tt.steps].Messages)[0]; !strings.HasSuffix(prompt, "Additional focus: What was seen.\nWhat was paid.") {
					t.Errorf("the summary's request ends %q", prompt[max(0, len(prompt)-80):])
				}
			}
		})
	}
}
