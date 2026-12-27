package ai

import (
	"context"
	"errors"
	"iter"
	"slices"
	"testing"
)

// streamsFunc is a ProviderStreams of a function.
type streamsFunc func(Model) iter.Seq[AssistantMessageEvent]

func (f streamsFunc) Stream(_ context.Context, m Model, _ Context, _ Options) iter.Seq[AssistantMessageEvent] {
	return f(m)
}

// answering is a provider whose every model answers text.
func answering(id, text string) *Provider {
	return CreateProvider(CreateProviderOptions{ID: id, API: streamsFunc(func(m Model) iter.Seq[AssistantMessageEvent] {
		return EventsOf(context.Background(), Answer{Message: AssistantMessage{Content: Contents{TextContent{Text: text}}}}, nil)
	})})
}

// A request goes to the provider of its model.
func TestModelsStreamThroughTheProvider(t *testing.T) {
	ms := CreateModels(answering("a", "from a"), answering("b", "from b"))
	for service, want := range map[string]string{"a": "from a", "b": "from b"} {
		msg, err := ms.Complete(context.Background(), Model{Provider: service}, Context{}, Options{})
		if err != nil || msg.Text() != want {
			t.Errorf("%q: %q, %v", service, msg.Text(), err)
		}
	}
	ms.SetProvider(answering("b", "from the new b"))
	ms.DeleteProvider("a")
	if msg, _ := ms.Complete(context.Background(), Model{Provider: "b"}, Context{}, Options{}); msg.Text() != "from the new b" {
		t.Errorf("after SetProvider: %q", msg.Text())
	}
	if _, err := ms.Complete(context.Background(), Model{Provider: "a"}, Context{}, Options{}); err == nil {
		t.Error("a deleted provider answered")
	}
}

type choicesFunc func(Choice) Chosen

func (f choicesFunc) Choose(_ context.Context, _ Model, c Choice, _ Options) (Chosen, error) {
	return f(c), nil
}

// A provider converses, chooses, or fails with words for a person.
func TestModelsChoose(t *testing.T) {
	first := CreateProvider(CreateProviderOptions{ID: "c", Name: "C", Choices: choicesFunc(func(c Choice) Chosen { return Chosen{Name: c.Options[0].Name} })})
	ms := CreateModels(answering("a", "from a"), first)
	c := Choice{Options: []ChoiceOption{{Name: "x"}, {Name: "y"}}}
	if got, err := ms.Choose(t.Context(), Model{Provider: "c"}, c, Options{}); err != nil || got.Name != "x" {
		t.Errorf("%+v, %v", got, err)
	}
	if _, err := ms.Choose(t.Context(), Model{Provider: "a"}, c, Options{}); !errors.Is(err, ErrRejected) {
		t.Errorf("a provider that converses: %v", err)
	}
	if _, err := ms.Choose(t.Context(), Model{Provider: "none"}, c, Options{}); err == nil {
		t.Error("a provider nobody knows chose")
	}
	if _, err := ms.Complete(t.Context(), Model{Provider: "c"}, Context{}, Options{}); !errors.Is(err, ErrRejected) {
		t.Errorf("a conversation with one that chooses: %v", err)
	}
}

func TestSupportedThinkingLevels(t *testing.T) {
	str := func(s string) *string { return &s }
	for _, c := range []struct {
		name string
		m    Model
		want []ThinkingLevel
	}{
		{"no reasoning", Model{ThinkingLevelMap: ThinkingLevelMap{ThinkingMax: str("max")}}, []ThinkingLevel{ThinkingOff}},
		{"defaults", Model{Reasoning: true}, []ThinkingLevel{ThinkingOff, ThinkingMinimal, ThinkingLow, ThinkingMedium, ThinkingHigh}},
		{"nil drops, xhigh and max opt in", Model{Reasoning: true, ThinkingLevelMap: ThinkingLevelMap{ThinkingOff: nil, ThinkingMinimal: nil, ThinkingMax: str("max")}},
			[]ThinkingLevel{ThinkingLow, ThinkingMedium, ThinkingHigh, ThinkingMax}},
	} {
		if got := SupportedThinkingLevels(c.m); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestClampThinkingLevel(t *testing.T) {
	str := func(s string) *string { return &s }
	m := Model{Reasoning: true, ThinkingLevelMap: ThinkingLevelMap{ThinkingOff: nil, ThinkingMinimal: nil, ThinkingMedium: nil}}
	for _, c := range []struct{ in, want ThinkingLevel }{
		{ThinkingOff, ThinkingLow},
		{ThinkingLow, ThinkingLow},
		{ThinkingMedium, ThinkingHigh},
		{ThinkingMax, ThinkingHigh},
		{"bogus", ThinkingLow},
	} {
		if got := ClampThinkingLevel(m, c.in); got != c.want {
			t.Errorf("clamp %s: %s, want %s", c.in, got, c.want)
		}
	}
	if got := ClampThinkingLevel(Model{}, ThinkingHigh); got != ThinkingOff {
		t.Errorf("no reasoning: %s, want off", got)
	}
	if got := ClampThinkingLevel(Model{Reasoning: true, ThinkingLevelMap: ThinkingLevelMap{ThinkingXHigh: str("xhigh")}}, ThinkingMax); got != ThinkingXHigh {
		t.Errorf("max down: %s, want xhigh", got)
	}
}
