package runtime

import (
	"context"
	"encoding/json"
	"iter"

	"github.com/zero-agentic/harness/agent"
	"github.com/zero-agentic/harness/ai"
	"github.com/zero-agentic/harness/compaction"
	"github.com/zero-agentic/harness/extensions"
	"github.com/zero-agentic/harness/models"
	"github.com/zero-agentic/harness/session"
	"github.com/zero-agentic/harness/usage"
)

// Options are what the conversations of an app share.
type Options struct {
	// Key returns the API key of a model (as Config names it): models.ErrNoKey when
	// its provider needs one and has none. It is asked as each stretch
	// starts and as the model changes; nil is no key.
	Key func(ctx context.Context, m ai.Model) (string, error)
	// Stream makes one request (agent.Config.Stream).
	Stream func(ctx context.Context, m ai.Model, c ai.Context, o ai.Options) iter.Seq[ai.AssistantMessageEvent]
	// Resolve completes a model as Config names it with what the catalog
	// knows of it; nil leaves it as it is.
	Resolve func(ai.Model) ai.Model
	// Compose makes the user message of a send (agent.Config.Compose), also
	// for a conversation read back from its file.
	Compose func(parts []agent.Message) ai.UserMessage
	// Usage counts the tokens of each request; nil counts nothing.
	Usage *usage.Log
	// Learned is what was learned of the models (agent.Config.Learned).
	Learned *ai.Learned
	// Dir is the folder of the conversations' files (session);
	// empty keeps none.
	Dir string
	// Go runs f on a goroutine, and reports false when it cannot, as the app
	// closes; nil runs it on a goroutine of its own.
	Go func(f func()) bool
	// Notify is called after each change of a conversation's status, never
	// under its lock.
	Notify func()
	// Compaction are the app's part of the conversations' summaries
	// (compaction.Hooks).
	Compaction compaction.Hooks
	// CompactionSettings say when the conversations with a model are
	// compacted and how much stays, asked each time they are needed; nil
	// is compaction.DefaultSettings for its window.
	CompactionSettings func(m ai.Model) compaction.Settings
	// Streamed is called as the model's answer streams in (Streaming): as
	// it begins and ends and, between, at most once every 50 ms, never
	// under the conversation's lock; nil is not told.
	Streamed func()
	// Cwd is the extensions' working folder (extensions.Context.Cwd),
	// which the file's header keeps; Restore takes the header's.
	Cwd string
	// Models is the extensions' model registry; nil is none.
	Models *models.Store
}

// Request is a conversation to start.
type Request struct {
	// ID names the conversation, and its file unless FileID does.
	ID     string
	FileID string
	// Agent is the agent the conversation runs, as its file's header names
	// it.
	Agent string
	// Task is the words it begins with; By who gave them, empty for the
	// person.
	Task, By string
	Config   Config
	// Once is a conversation of one stretch: Continue does not carry it on,
	// and one that ends before it reached anything keeps no file.
	Once bool
}

// Hooks are the app's part of a conversation. Every field is optional.
type Hooks[A any] struct {
	// Stretch begins each stretch, on its goroutine, and gives its hooks.
	// An error ends the stretch as Error, with the error's text.
	Stretch func(ctx context.Context, st StretchStart) (StretchHooks, error)
	// Continue changes the status, under the conversation's lock, as Continue
	// or Start shows a stretch that goes on from an ended one.
	Continue func(st *Status[A])
	// Meta is the app's part of the file's header (session.Header.Meta), as
	// the file is made.
	Meta func() json.RawMessage
	// Filed is told how the file stands when it is made, continued and
	// ended.
	Filed func(b session.Brief)
	// Ended shows the end of a stretch, after its file was closed, by
	// calling show; nil calls show.
	Ended func(show func())
	// Redact is what the file keeps; nil keeps everything as it is.
	Redact Redactor
	// Local says the conversation works on nothing outside its file: it
	// never has a Ref, and Continue carries it on all the same.
	Local bool
}

// StretchStart is what Hooks.Stretch is told of the stretch.
type StretchStart struct {
	// First is the first stretch of a new conversation. Fresh is a stretch
	// whose agent is new: the first, or the first after Restore, whose
	// messages are Loaded.
	First, Fresh bool
	Loaded       []agent.Message
	// By is who started the stretch, empty for the person.
	By string
}

// StretchHooks are one stretch's hooks. Every field is optional.
type StretchHooks struct {
	// Config, for the first stretch, replaces the conversation's; a model
	// or a thinking level chosen meanwhile (SetModel, SetThinking) stays.
	Config *Config
	// Extensions are the stretch's, in order, loaded into a runner of the
	// stretch's own: they reach what the conversation works on
	// (session_start, SetRef), open the stretch (before_agent_start), and
	// their tools are the agent's. An extension that aborts before the
	// first request ends the stretch.
	Extensions []Extension
	// Tools says which registered tools the stretch has, nil is every
	// one.
	Tools func(name string) bool
	// CompactionInstructions are custom instructions of the summaries
	// written while the stretch runs (compaction.Hooks).
	CompactionInstructions string

	// Prompt is the app's part of the built system prompt: its preamble,
	// sections and guidelines. The runtime adds the active tools with their
	// snippets and guidelines, and Options.Cwd.
	Prompt extensions.BuildSystemPromptOptions
	// UI is the extensions' UI for the stretch; nil is none, as for a
	// stretch nobody watches (extensions.Context.HasUI false).
	UI extensions.UIContext
	// OnError is told the errors of the extensions' handlers.
	OnError func(e extensions.ExtensionError)
	// On is told the agent's events, after the file and the status.
	On func(e agent.Event)
	// End is called once as the stretch ends, whatever ended it, with the
	// end so far and, when the agent ran, how its last run ended. It
	// returns the stretch's end.
	End func(ctx context.Context, end End, summary string, ran *agent.End) (End, string)
}
