# harness

A foundation for AI agents in Go: model APIs, the agent loop, conversation files, compaction, skills and extensions. Its packages follow [pi](https://github.com/earendil-works/pi). It uses no vendor SDK and no cgo.

```sh
go get github.com/zero-agentic/harness
```

| Package | What it is |
|---|---|
| `ai`, `ai/api`, `ai/providers` | models, messages, streams, costs; the Anthropic Messages, OpenAI Responses and Chat Completions APIs; known services |
| `models` | the providers of an app's settings |
| `agent` | the agent loop |
| `session`, `compaction` | conversation files and their summaries |
| `extensions`, `runtime` | tools, events and one conversation |
| `skills`, `tools` | Agent Skills and file tools |
| `schema`, `frontmatter`, `golden` | JSON Schema, YAML front matter, golden files for tests |

`imports_test.go` holds what each package may import. The design is in [docs/design.md](docs/design.md).

```sh
go build ./... && go vet ./... && go test ./...
```

Apache-2.0. Ported code keeps its licenses in [NOTICE.txt](NOTICE.txt).
