# Development rules

A Go library for AI agents, used by several apps. The design is in `docs/design.md`; change it with the code.

## Commands

- Before every commit: `gofmt -l .`, `go vet ./...`, `go test ./...`.
- After a change to `agent`, `runtime`, `session`, `usage` or `extensions`: `go test -race` on it.
- CI runs on Linux, macOS and Windows with `CGO_ENABLED=0`.
- `go test ./<package> -update` rewrites golden files. Run the tests again without it and read the diff.

## Layers

```text
runtime                               one conversation
extensions/permission                 the gate before a call
extensions/toolsearch                 tools the model searches for
tools                                 file tools, web search
images   documents   websearch        pictures, documents, the web
extensions                            events, tools and the API extensions get
compaction   session   skills         summaries, files, skills
agent                                 the loop
models   usage                        settings, tokens and cost
ai/providers                          services and their models
ai/api                                model APIs
ai                                    messages, streams, errors, costs
schema   frontmatter                  formats
golden   ai/api/apitest               tests
```

- Imports point down. `imports_test.go` lists them; a new package or import is added there first.
- `ai`, `agent` and `runtime` each work without the layers above them.
- No package knows an app. Limits, prompts, texts for people and policy stay in the app and come in through `Config`, `Options`, `Hooks` or an extension.
- No vendor SDK and no cgo. A dependency needs approval.

## Where code goes

| Change | Place |
|---|---|
| A service | `ai/providers/<vendor>.go`, its models in `<vendor>_models.go`, listed in `all.go` |
| What a model can do or costs | the catalog in `ai/providers` |
| How a service differs from its API | a `Compat` field in `ai/model.go`, read in `ai/api` |
| A model API | `ai/api/<api>.go`, made available in `provider_streams.go` |
| A step of the loop | `agent/loop.go`, `request.go` or `tool_calls.go`; its hook in `config.go` |
| An event for extensions | `extensions/events.go`, `api.go` and `runner.go`, sent from `runtime` |
| An entry of the conversation file | `session/entries.go`, and every reader: `load.go`, `outline.go`, `read.go` |
| A file tool | `tools/<tool>.go`, listed in `tools.go`, its file in `target.go` |
| A kind of document `read` understands | `documents/<kind>.go`, told apart in `extractor.go` |
| A search engine | `websearch/engines.go` |
| Anything one app needs | the app |

## Packages and files

- A package is one layer or one capability. No `util`, `common`, `helpers` or `types` package.
- One concept, one file, named after it in `snake_case`. A second concept is the reason to split a file; its length is not.
- Order: imports, exported types, the public entry, then what it calls, in the order it is called. A constant or variable stands above its first user.
- Package names are one lowercase word and do not repeat in their names: `usage.Log`, not `usage.UsageLog`.

## Code

- One name for one thing, in code, docs and JSON. Use the words of `docs/design.md`.
- Closed sets are string types with constants. Variants are an interface with an unexported method and a type switch.
- An interface, a hook or an option exists when two callers differ, never in advance.
- A helper with one short call site is written in place. The same lines are not written twice.
- A boolean parameter states a fact (`isError`, `isDir`). What a function does is two functions or a typed value, never a `true` at the call.
- `ctx` is the first parameter. No `context.Background()` where a caller has a context.
- Check input where it enters: API answers, files, tool arguments. Trust types and own callers after that.
- An error an app acts on is a sentinel or a type. A text the model or a person reads is a sentence; others start with the package's name. Wrap with `%w`. No error holds a key.
- `panic` is for a mistake in the caller's code.
- Packages return errors. Only `runtime` logs, and only what it could not write to a file.
- No `init`. No package variable holds an app's state.
- State that goroutines share has one lock and one owner. Values handed out are copies.
- No old formats, aliases, fallbacks or migrations. A change of the conversation file raises `session.Version`.
- No dead code, no commented-out code, no `TODO`.

## Comments

- Every export has one: what it is or guarantees.
- Inside a function: only a reason the code cannot show, such as a race, a cost or a service's rule.
- Not what the next line does, not the history of a change, not another project.

## Tests

- One `<source>_test.go` for a source file. What several test files use is in `helpers_test.go`; what several packages use is a package, as `golden` and `ai/api/apitest`.
- The standard `testing` package. Tables for cases, `t.Run` when a case needs its own setup.
- A test holds a behaviour an app can see. One behaviour, one test.
- No network, keys or real services. A fake server answers through `ai/api/apitest`; the loop runs on a scripted stream.
- A bug fix comes with the test that failed.
- `ai/api/testdata/requests` holds requests byte for byte. A refactor leaves it unchanged; a change on purpose is a commit of its own.
- `TestLoadedRequestEqualsLive` holds that a conversation read from its file sends what the live one would.
- Copied test data and code keep their license in `NOTICE.txt`.

## Working

- Read a file in full before changing it, and see how its neighbours solve the same thing.
- Ask before a change of the public API, the conversation file, the layers or the dependencies, and before removing a feature.
- Report a cause outside the task; do not work around it.
- Delete what a change makes unused.

## Git

- Commit, tag and push only when asked.
- `feat(): …`, `fix(): …`, `refactor(): …`, `chore(): …`, with an optional scope: `feat(ai): …`. One short line.
- Stage paths by name. Leave changes that are not yours.
- No `git reset --hard`, `git checkout .`, `git clean`, `git stash`, `--no-verify` or force push.

## Releases

- Before v1, a breaking change raises the minor version, anything else the patch.
- Tag a commit of `main` after CI passed. A pushed tag never moves.
