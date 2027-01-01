# Design

harness is a set of layers for AI agents. An app takes the layers it needs: `ai` for single requests, `agent` for a loop in memory, `runtime` for conversations that live in files. Nothing here knows an app; what an app needs goes in through a field of a `Config`, `Options` or `Hooks`, or through an extension. The rules for changing it are in [AGENTS.md](../AGENTS.md).

## Layers

| Package | What it is | Imports |
|---|---|---|
| `golden` | golden files for tests | nothing |
| `frontmatter` | the YAML front matter of Markdown files | `go.yaml.in/yaml/v3` |
| `schema` | JSON Schema validation (drafts 2020-12 and 7), with coercion and the format checks | `golang.org/x/text/unicode/norm` |
| `ai` | models, messages, events, streams, costs, and the validation of tool arguments | `schema` |
| `ai/api` | the model APIs | `ai` |
| `ai/providers` | the known services and their models | `ai`, `ai/api` |
| `models` | the services a person set up, known and added, and what they said of the models they typed in | `ai`, `ai/providers` |
| `usage` | the tokens and the cost of the requests, by day, service and model | `ai` |
| `agent` | the agent loop | `ai` |
| `session` | a conversation's file | `ai`, `agent` |
| `compaction` | summaries of what a conversation outgrew | `ai`, `agent` |
| `skills` | skills in the Agent Skills format, and the tool that reads them | `frontmatter`, `ai`, `go.yaml.in/yaml/v3` |
| `extensions` | the extension runner: events, tools, the API extensions get | `ai`, `agent`, `session`, `models` |
| `extensions/permission` | the gate between a call and its tool, and the paths an app protects | `extensions`, `tools`, `golang.org/x/text` |
| `extensions/toolsearch` | `tool_search`, which loads the tools not offered up front | `agent`, `extensions`, `session`, `golang.org/x/text/unicode/norm` |
| `images` | pictures as the model APIs take them | `golang.org/x/image` |
| `documents` | the text of PDF, Word and Excel files | `go-pdfium` on `wazero`, `excelize` |
| `websearch` | the web's search engines, and the pages they find | `go-readability`, `golang.org/x/net/html` |
| `tools` | the file tools: read, write, edit, ls, find and grep; and web_search | `ai`, `agent`, `extensions`, `images`, `schema`, `websearch`, `golang.org/x/text/unicode/norm` |
| `runtime` | one conversation, its extension runner and its system prompt | `ai`, `agent`, `session`, `compaction`, `extensions`, `models`, `usage` |

A program that also imports the standard library's `runtime` names this one `hrt`.

## Models: `ai`

The caller keeps the conversation and every request carries it. Every request of a conversation streams.

- `ai.Model{ID, Name, API, Provider, BaseURL, Reasoning, ThinkingLevelMap, Input, Cost, ContextWindow, MaxTokens, CompletionsCompat, MessagesCompat, ResponsesCompat}`. APIs: `anthropic-messages`, `openai-completions`, `openai-responses`, `azure-openai-responses`, `google-generative-ai`, `google-vertex`, `bedrock-converse-stream`, and `systemone`, whose models only choose. `Input` empty, `Cost` nil and 0 for a size are unknown. What a model can do is a fact of the model, kept in the catalog, under what the person typed in.
- Messages are `UserMessage`, `AssistantMessage{Content, API, Provider, Model, ResponseModel, Usage, StopReason, ErrorMessage}` and `ToolResultMessage`. Blocks are `TextContent`, `ThinkingContent`, `ImageContent`, `ToolCall`, and `OpaqueContent` (a block only its own API reads back: Anthropic's `fallback`). Signatures ride on the blocks.
- `ai.Models` holds the providers (`CreateProvider`: id, name, address, models, and the `ProviderStreams` of its API); `Stream` and `Complete` send a request to its model's provider. `ai/api` has the APIs and `OpenAI()`, the route of every OpenAI-API provider; `ai/providers` the known services, their models (`<vendor>_models.go`) and `Normalize`, which fills a model from the catalog.
- **Where and who.** `BaseURL` is all of where a request goes, `Options.APIKey` all of whose it is; no API has settings of its own. The project and location of Vertex AI, the region of Bedrock and the resource and API version of Azure are in the address, which `api.VertexURL`, `api.BedrockURL` and `api.AzureURL` write. The secret is one string in the form its service gives it out: an API key, a Google credentials file (a service account's or a person's; `google_auth.go` gets the access tokens and keeps them until they expire), or AWS access keys (`api.AWSKeys`; `aws_sigv4.go` signs with them).
- **Gemini** (`ai/api/google_shared.go`) is one API at two addresses, Google's own, which the known service Google Gemini is on, and Vertex AI's. Each thought signature goes back on the part it came on. Models before 3 think within a budget, name no calls and read a result's pictures in a message after it; later ones think at a level.
- **Bedrock** (`ai/api/bedrock_converse_stream.go`) is ConverseStream for every vendor's models, over AWS's event stream (`aws_event_stream.go`); a model's thinking is asked for in its vendor's words. The catalog knows Claude's models there, without a price.
- **Choices** (`ai/choice.go`, `ai/api/system_one.go`): `Models.Choose` asks one `Choice`, a state, a question and its options, and answers with the option, its confidence and every probability. It is one JSON request, not a stream, and no part of the loop. A provider has `ProviderStreams`, `ProviderChoices` or both, and refuses what it has not. The options go in the caller's order, since the answer depends on it; an answer that is no option is a bad answer. What a confidence is worth is the app's to say. `Check` asks such a model to choose, and `models.List.Enabled` leaves its provider out.
- Events: start, text, thinking and tool-call start, delta and end, then `DoneEvent` or `ErrorEvent`, the last. `ai/api/sse.go` decodes server-sent events. Tool arguments are parsed once at the end, and repaired when they are not quite JSON. A 2xx answer that is not the API's stream of events is a bad answer; a 2-minute idle timeout between reads replaces a total timeout.
- Errors are typed (`APIError`, `ErrorKind`: auth, credit, not found, rate, server, overflow, no tools, tools only on Responses, rejected). The API layer tries a request three times (429, 5xx, no connection) before the answer begins; after that the agent asks again.
- **Routing** (`ai/api/route.go`): a model on an OpenAI API goes to the API of its last answer in the conversation; else Responses for a model whose `API` is Responses or that `ai.Learned` knows needs it; else Chat Completions first, which moves the same conversation to Responses, for good, when it refuses the tools and points there. An address without Responses gets Chat Completions' error.
- **Another model's turns** (`ai/api/transform_messages.go`): a turn of the request's model (provider, API and id; any Claude model on Anthropic's own address) goes with its thinking and signatures. Another model's loses thinking, signatures and opaque blocks; its call ids that fail `^[a-zA-Z0-9_-]{1,40}$` become a hash of the old, which their results follow; a turn with neither text nor calls is left out. Turns that ended `error` or `aborted` go; a call with no result gets "No result provided".
- **Pictures** follow the model: its `Input` when the catalog knows it, else `ai.Learned`. A 400 to a request with pictures is retried without them only for a model of unknown inputs, and the model is learned to read none only when the retry is answered. Each picture a model cannot read is a note where it would go.
- **Thinking**: `Options.Thinking` is the person's level, clamped per request (`ClampThinkingLevel`: up, then down). Anthropic adaptive models get `thinking:{type:"adaptive", display:"summarized"}` and `output_config.effort`; off is the model's off value, else `disabled`; a model that has none clamps to low. On Anthropic's own address the effort of each turn is sent as a mid-conversation effort message, so a level change keeps the cache. Responses: `reasoning:{effort, summary:"auto"}` and `include:["reasoning.encrypted_content"]`; GPT-6 carries the level in `configuration_update` items. Chat Completions: the formats `reasoning_effort`, `deepseek`, `qwen`, `zai` and `openrouter`, and `reasoning_content: ""` on turns of a model whose compat needs it.
- **The window** (`ai/window.go`): `EstimateContext` is the size of a request, the usage of the last answer that tells it plus 4 characters a token for what follows; with no such answer, the system prompt and the tools count too. `AnswerRoom` is the `max_tokens` of the APIs that need one: the model's longest answer up to 64,000, else 16,000, as far as the window has room for it after the request and a margin for the estimate. `Options.Uncached` is for a request no later one goes on from: it asks for no prompt cache.
- **Overflow**: a 413, or a 4xx (not 429) whose message says so, is `ErrOverflow`; so is an empty answer whose input filled the window. `CutByWindow` tells an answer the end of the window cut off from one that reached the model's longest.
- `ClearOld`: past `KeepChars` (160,000 characters, a picture counting 6,000) the results of all but the last `KeepResults` (5) calls are flagged `Cleared`, all at once, so the cache breaks once per clear. Not for services that clear themselves (Anthropic's own address, `clear_tool_uses`), nor for a Claude model behind another address: its thinking belongs to the history as it was.
- `ValidateToolCall` and `ValidateToolArguments`: the arguments, copied, are coerced and checked by `schema`, with one compiled validator per schema, kept by its JSON; a failure reads `Validation failed for tool "X":`, a `  - path: message` line per error, then the arguments received.
- `CalculateCost(m, at, usage)` prices a turn with the model it went to, at its time: dated prices, tiers and off-peak rates. A model without `Cost` is unpriced.

`models` keeps the services of an app's settings. A model the person typed in may carry `models.Capabilities` (reasoning, the level map, pictures, window, longest answer); `models.Store.Describe` resolves a model as `Normalize` does and lays those over it. `models.ErrNoKey` and `models.ErrNoModel` say that none is set.

`usage.Log` counts requests, tokens and cost by day, service and model in one JSON file, for 180 days, and sends nothing anywhere. A nil `*Log` counts nothing.

## The loop: `agent`

An `Agent` keeps two views of one conversation. The log (`Messages`) is what happened: every message has an id (`m<n>`, from a counter `Snapshot.Seq` carries), a kind, a sender (`From`, empty for the person) and its quotes. The wire is what the model is given, in the order the APIs need: the results of the model's calls, then one user message that `Config.Compose` makes of everything sent with them. The agent owns the wire, so `ClearOld` and compaction work on one slice for the agent's life; `session.Load` rebuilds it with the same functions.

| File | What it holds |
|---|---|
| `agent.go`, `config.go` | the agent, its methods and its hooks |
| `state.go` | the log and the wire |
| `loop.go` | a run: turns, the queues, how it ends |
| `request.go` | one request: composing it, reading its answer, asking again |
| `tool_calls.go` | the calls of an answer |
| `queue.go`, `compaction.go`, `event.go` | the queues, a summary applied to the wire, the events |

- Kinds: `said`, `assistant`, `tool_result`, `summary`, `custom`; an app adds its own, which match `^[a-z_]+$`.
- `AgentTool`: the `ai.Tool` it is offered as, `Label`, `PrepareArguments` (raw arguments before validation), `OutputSchema`, `Execute(ctx, id, params, onUpdate)`, `Replay`, `ExecutionMode` (`Sequential`, `Parallel`; empty follows `Config.ToolExecution`, whose own default is parallel). Of an `AgentToolResult`, `Content` is what the model reads and `Details` the app's; a batch whose results all say `Terminate` asks for no more requests.
- Hooks: `BeforeToolCall` may block a call, `AfterToolCall` replaces a result field by field, `FinishTurn` runs after every turn (`ActionEnd` ends the run, `ActionContinue` makes sure one more request goes; for a request that failed, was aborted or was declined it is only told), `PrepareRequest` runs before every request, `PrepareNextTurn` before each later turn, `TransformContext` on the messages of a request. The loop has no limits: they are the app's.
- Queues: `Steer` waits for the next request, `FollowUp` until the agent would stop. `Append` adds messages for the next request without asking for one. `SteeringMode` and `FollowUpMode` are `one-at-a-time` (the zero value) or `all`.
- `SetModel`, `SetThinking`, `SetSystemPrompt` and `SetTools` work from any goroutine, from the next request.
- `End{Reason, Err}`: `terminated`, `idle`, `aborted`, `refused`, `failed`. A stream error comes back as it is, so `errors.As` finds `*ai.APIError`.
- Events come by value on the goroutine of `Run`, in order: `MessageAdded`, `MessageStart`, `MessageUpdate`, `MessageEnd` (whose handler may `Replace` the answer before the log keeps it), `Cleared`, `TurnStart`, `ToolExecutionStart`, `ToolExecutionUpdate`, `ToolExecutionEnd` (every call, blocked and unknown ones too, with how long it ran), `TurnEnd` (the answer, the error, and the model that prices it), `Compacted`, `RunEnd`.

A turn:

1. `PrepareNextTurn`, after the first. A done context ends the run (`Aborted`, with the context's cause).
2. `Compact`, when it says so.
3. The send is composed: the last turn's results, then one user message of the first messages, the appended messages and follow-ups, then the steered messages, never inside a result.
4. `PrepareRequest`, `ClearOld`, `TransformContext`, and the request. An answer that broke off after it began is asked for again after 1 s, then 3 s; its usage counts.
5. The calls, in the model's order: one after the other when any call's tool is sequential, else prepared one by one and run together. Each is looked up, its arguments prepared and validated, then `BeforeToolCall`, `Execute`, `AfterToolCall`. A call with bad arguments, of an unknown tool or blocked gets an error result (`error: <code>` and a line of text). An answer cut off at its length runs none of its calls. Every call gets its result, also in a run that was aborted, so the conversation stays valid.
6. `FinishTurn`. With no calls, or a batch whose results all terminate, steered messages are the answer (go on), else a follow-up, else the run ends.

## Conversation files: `session`

What the model read, in a JSONL file, one entry a line, in the order it happened. The header's type is `transcript` and its `version` 2; another version is not read. The list is flat: a conversation has no branches.

| Entry | Holds |
| --- | --- |
| header (`transcript`) | `id`, `agent`, `created`, `task` (Go `Ref`: what the conversation works as outside the file), `by` (who started it, empty for the person), `words`, `model`, `thinking`, `limits` (of each stretch), `session`, `cwd`, and `meta`, the app's part |
| `message` | One message of the log: `kind`, `text`, `from`, `quotes`, pictures by file name, and for `assistant` its `content` blocks, `api`, `model`, `stop`, `usage`, `effort`; for `tool_result` `call`, `tool`, `error`, `screens` (how many pictures it had: a result's pictures are never kept) |
| `send` | A request: `id` is the wire's user message, `parts` the messages it was composed of |
| `clear` | Wire messages `ClearOld` newly marked |
| `stretch` | The conversation goes on; `by` who continued it. The header opens the first |
| `queued` / `unqueued` | A message sent to the conversation that the model has not read, with its `queue` (`steer` or `follow_up`). `unqueued` takes ids out of their queue with a `reason`: `taken` (back to the person), `returned` (a stretch stopped: waiting to be taken) or `stopped` (another's message dropped). The `message` that reads it keeps the id |
| `end` | A stretch ended: the end, its summary, `met` (a condition the app gave it held) |
| `model` / `thinking` | Another model or level, from the next request; the last wins. A turn is priced with its own model |
| `compaction` | A summary: `first_kept`, `tokens_before`, `reason`, the model and usage, `details` |
| `usage` | What a request used that no other entry keeps (a summary that was not applied) |
| `app` | A change of the app's own state; the model never reads it |

- `Create`, `Open` (to append; cuts off a last line a crash cut short), `Append`, `Sync`, `Close`, `Remove`. Pictures the person sent are files in `<id>.pictures` next to it. Lines are written with HTML escaping off.
- Readers share one scan of the file (`read.go`): `Load` rebuilds the conversation (`load.go`), and an agent started from it builds the same next request as the one that wrote the file; `ReadOutline` tells what a window shows (`outline.go`); `Stat`, `Peek` and `List` read only what a list of conversations needs.
- A crash: a turn whose calls were not all answered, and what follows it, is left out of `Load` and `ReadOutline` alike (`cut.go`); a message it had read is pending again (`queue.go`).

## One conversation: `runtime`

`runtime.AgentSession[A]` is one conversation: its stretches (one run of the agent each), the messages sent to it, its file and its model. `A` is the app's part of the status. An app that has many conversations keeps them itself.

| File | What it holds |
|---|---|
| `options.go`, `types.go` | what an app gives, and the status it gets |
| `agent_session.go` | the session, its status and its agent |
| `stretch.go` | a stretch, from its start to its end |
| `inbox.go`, `model.go`, `compaction.go`, `streaming.go` | the messages sent to it, changes of its model, its summaries, the answer that streams in |
| `persist.go`, `restore.go` | writing its file, and coming back from it |
| `host.go`, `system_prompt.go`, `resource_loader.go` | the extensions of a stretch, the system prompt, instruction files |

- `New` makes a conversation from a `Request`; `Start` runs its first stretch, `Continue` the next with a message. `Restore` reads one back from its file. `Stop` aborts. `Status`, `Update`, `Changed` and `Wait` read and change the status under one lock, with a version.
- One `agent.Agent` serves all stretches; each sets its model, key, level, prompt and tools.
- `Steer` and `FollowUp` write a message to the file before the status shows it. After a stop, and after a crash, the person's unread messages go to `Status.Returned` until `TakeReturned`, and others' are dropped.
- **When a run would end with messages queued**, the stretch starts another, after a normal end only. Otherwise it asks `agent_before_settle`, and runs again when a handler sets `Continue` or messages were queued meanwhile. The queues close at the last look, under the session's lock: a message after it gets `ErrNotRunning`.
- `SetModel` and `SetThinking` work from the next request, writing the entry first. A model whose window could not hold even a request that summarizes the conversation is refused (`ErrTooLong`).
- `Streaming` is a copy of the answer as far as it came; it does not bump the version, and `Options.Streamed` is called at most every 50 ms.
- The file gets a turn once its calls have their results, then the turn and its results together; `Hooks.Redact` changes what the file keeps, never what the model reads. It is synced at each `send` and at the end of a stretch. A write error stops writing for that stretch and is logged once; the conversation goes on.
- `Options` are what every conversation of an app shares; `Hooks` one conversation's; `StretchHooks` one stretch's, asked for as it begins.
- Each stretch loads its extensions into a runner of its own: `session_start`, then the file is created once the first stretch got that far, the active tools and the system prompt, `before_agent_start`, the run with `tool_call`, `tool_result`, `turn_end`, `context` and the events of a compaction, then `agent_end`, `agent_before_settle` and `agent_settled`. An extension that aborts with `EndCause` ends the stretch with that end. `SetActiveTools` changes the tools from the next turn.
- `Config.Limits` (`Steps`, `Time`, `Cost`; tokens at `usage.TokensPerDollar` for an unpriced model) are the app's to keep, in an extension.

## Tools

`tools` makes tool definitions; an app registers those it wants. The file tools find a file the same way, `TargetOf` tells which one a call is about, by its real path, and each works through its `Operations`, the local file system by default.

- **Pictures**: `read` tells a picture by its bytes. `images.Process` turns what the APIs do not take into PNG, sets a photograph upright by its EXIF orientation, and fits it to 2000 by 2000 pixels and 4.5 MB of base64. A picture that claims more than 100 million pixels is not decoded.
- **Documents**: `read` asks `ReadToolOptions.ExtractText` before it reads a file as text, so an app that wants no PDF does not carry PDFium. `documents.Extractor` is one: PDFium runs as WebAssembly with the file's bytes, no folder, 1 GB of memory and a minute of time, and a stop ends the call it is in. Word and Excel files are read as their XML, within a limit of what they unpack to. The text has a line for each page or sheet, and `offset` and `limit` work on it.
- **Changes**: `write` and `edit` tell `BeforeWrite` what the file holds and will hold; its error keeps the file as it is. `Skip` of `grep` and `find` leaves places out, and the result says how many.
- **Search**: `websearch.Client` asks DuckDuckGo, 360 for a query with Chinese characters, then Bing, until one finds something related to the query. It opens the first 5 results together and keeps up to 4,000 characters of each: of a long page, the paragraphs that share the most words with the query. It opens http and https pages with public names and addresses only, at every redirect, without cookies or a referrer. A name that leads into the person's network is for the dialer of the app's `http.Client` to refuse.

## Extensions of its own

- `permission.NewPermissionGate` hears every `tool_call`, tells the app's `Judge` the tool's annotations and the file a call is about, and lets it run, blocks it with a reason, or waits for the app's `Ask`. An error blocks the call. `ProtectedPaths` matches real paths as APFS and NTFS compare names. Which places are protected and what each mode allows is the app's.
- `toolsearch`: a tool whose `Exposure` is `Deferred` is registered and not active. `tool_search` ranks those by BM25 over their names, descriptions and parameters, and makes the best ones active, so the model has them from its next request. Its result keeps their names, and a conversation that goes on starts with them.

## Compaction

`compaction` decides and writes a summary; `agent.ApplyCompaction` applies it to the wire, and `session.Load` replays it with the same function. It works the same for every service.

- **Who decides**: `ai` knows how large a request is and how long its answer may be; `agent` when to ask for a compaction, and how one is applied; `compaction.Prepare` whether there is one, and what it summarizes and keeps; `runtime` shows it, tells the extensions and counts what it used. The app chooses the rest, below.
- **When**: before each request, when the context no longer leaves the reserve free; when asked (`Compact`); and once after a request the model could not read for its length or had no room to answer whole, which then goes again. Before a request there is none with an unknown window, nor when the context would still take the reserve after it.
- **How much**: `compaction.Settings`, a reserve and what is kept. `DefaultSettings` are 16,384 tokens and about 20,000, each at most a quarter of the window, so half of it is left to the system prompt, the summary and the turns until the next one. After an overflow at most half of what did not fit is kept, whatever the window is said to be. The usage of the last answer corrects the estimates of the messages, which an app may add to as they are sent.
- **The cut**: back to the tokens kept, never at a result. A result too large for them is summarized with the rest once the model could not read it. A turn starts at a message of the person or an agent, a kind the app names, or a summary; a cut inside a turn summarizes the history and the start of the turn apart.
- **The app's part**:

| Where | What an app chooses |
|---|---|
| `Options.CompactionSettings` | the settings for each model, or none at all (`Enabled`); used as they are |
| `Options.Compaction` | what starts a turn, and data and text kept beside every summary |
| `StretchHooks.CompactionInstructions` | what a stretch's summaries look at besides |
| `session_before_compact` | to cancel a summary, or to make it: another model or prompt through `compaction.Prepare` and `Compact`, or words of its own |
| `session_compact`, `session_compact_failed` | to hear how each went |
| `Compact` of the session and of an extension's context | to ask for one, with instructions of its own, and hear its end |

- **The summary request**: the conversation as text without pictures or thinking (results cut to 2,000 characters), an earlier summary updated, the app's own instructions as an additional focus; the conversation's own model, key and level, `Uncached`. A `length`, `error` or `refused` stop or a tool call is a failure.
- **Applying it**: the wire becomes the summary, then the kept tail. Kept answers lose their thinking, opaque blocks, signatures and usage on the wire; the log keeps them whole.
- **Failure**: a threshold summary that fails is passed over (`Status.CompactFailed`); one that fails with an overflow ends the stretch. A stop during a summary writes nothing.
- **Cost**: the summary's usage counts as a turn's.
