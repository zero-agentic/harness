# harness

A Go library for building AI agents. It speaks to the models, runs the loop of answers and tool calls, keeps the conversation in a file, and lets an app add tools and change every step.

- **Models.** Anthropic Messages, OpenAI Responses and Chat Completions, Azure OpenAI, Gemini on Google and on Vertex AI, and Amazon Bedrock, streamed, behind one set of types. A catalog of known services with their context windows, thinking levels and prices.
- **Choices.** One question with a set of answers, for a model that only decides, such as TypeSafe's Jev: the option it chose and the probability of each.
- **Agent loop.** Tool calls with validated arguments, run together or one by one. Messages can be sent while it works, and hooks see every request, call and turn.
- **Conversations.** An append-only JSONL file that survives a crash. A conversation can stop, go on later, and change its model or thinking level on the way.
- **Long tasks.** Old tool results are cleared and early turns are summarized before the model's window is full.
- **Extensions.** Tools, events and system prompt sections are Go values, loaded for each run.
- **Tools and skills.** File tools that read, write, edit and search, also in pictures, PDF, Word and Excel files; a web search without an API key; a gate that asks the person first; and skills in the [Agent Skills](https://agentskills.io) format.

The core depends on the standard library, `golang.org/x/text` and `go.yaml.in/yaml/v3`. `images`, `documents` and `websearch` bring their own; PDF, the largest, is only in an app that imports `documents`. There is no vendor SDK and no cgo.

## Install

```sh
go get github.com/zero-agentic/harness
```

## Use

An agent with one tool:

```go
models := providers.NewModels()

weather := agent.AgentTool{
	Tool: ai.Tool{
		Name:        "weather",
		Description: "The weather in a city now.",
		Parameters: map[string]any{
			"type":       "object",
			"properties": map[string]any{"city": map[string]any{"type": "string"}},
			"required":   []string{"city"},
		},
	},
	Execute: func(ctx context.Context, id string, args map[string]any, onUpdate func(agent.AgentToolResult)) (agent.AgentToolResult, error) {
		return agent.TextResult(fmt.Sprintf("%s: 21 °C, clear", args["city"])), nil
	},
}

a := agent.New(agent.Config{
	Model:  providers.Normalize(ai.Model{Provider: providers.Anthropic, ID: "claude-opus-5-6"}),
	System: "Answer in one sentence.",
	Tools:  []agent.AgentTool{weather},
	Stream: models.Stream,
	Key:    func(context.Context) (string, error) { return os.Getenv("ANTHROPIC_API_KEY"), nil },
})
a.Subscribe(func(e agent.Event) {
	if e, ok := e.(agent.MessageEnd); ok {
		fmt.Println(agent.Message{Message: e.Message}.Text())
	}
})
end := a.Run(ctx, agent.Message{Message: ai.UserText("What is the weather in Oslo?")})
```

`end.Reason` says how the run ended. The whole program is in [`agent/example_test.go`](agent/example_test.go).

Use `ai` alone for single requests, `agent` for a loop that lives in memory, and `runtime` for conversations with files, extensions and summaries.

## Packages

Each layer knows only those above it in this table.

| Package | What it is |
|---|---|
| `schema`, `frontmatter`, `golden` | JSON Schema validation, YAML front matter, golden files for tests |
| `ai` | models, messages, streams, errors and costs |
| `ai/api` | the model APIs |
| `ai/providers` | the catalog of known services and models |
| `models` | the services a person set up, known and added |
| `usage` | tokens and cost by day |
| `agent` | the agent loop |
| `session` | the conversation's file |
| `compaction` | summaries of long conversations |
| `skills` | the skills of an app, and the tool that reads them |
| `extensions` | events, tools and the API extensions get |
| `extensions/permission`, `extensions/toolsearch` | the gate before a call, and the search for tools not offered up front |
| `images`, `documents`, `websearch` | pictures for a model, the text of documents, and of the web |
| `tools` | file tools and web search |
| `runtime` | one conversation, from its first message to its last |

The design is in [docs/design.md](docs/design.md).

## Develop

```sh
go vet ./... && go test ./...
```

The rules are in [AGENTS.md](AGENTS.md).

## License

[Apache-2.0](LICENSE). Third-party notices are in [NOTICE.txt](NOTICE.txt).
