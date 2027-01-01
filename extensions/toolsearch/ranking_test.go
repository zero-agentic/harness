package toolsearch

import (
	"slices"
	"testing"

	"github.com/zero-agentic/harness/extensions"
)

func TestTokenize(t *testing.T) {
	for text, want := range map[string][]string{
		"listIssues for the GitHub_repo": {"list", "issue", "git", "hub", "repo"},
		"searches queries HTTPServer":    {"search", "query", "http", "server"},
		"repo.issues/search:queries":     {"repo", "issue", "search", "query"},
		"搜索仓库GitHub_repo résumé":         {"搜索", "索仓", "仓库", "git", "hub", "repo", "résumé"},
		"书 を":                            {"书", "を"},
		"Поиск документов":               {"поиск", "документов"},
		"CAFÉ cafe\u0301":                {"café", "café"},
		" \t，。!? 😀 ":                     nil,
	} {
		if got := tokenize(text); !slices.Equal(got, want) {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}

func info(name, description string) extensions.ToolInfo {
	return extensions.ToolInfo{Name: name, Description: description}
}

// ranked is the names rank finds.
func ranked(query string, limit int, tools ...extensions.ToolInfo) []string {
	var out []string
	for _, i := range rank(query, tools, limit) {
		out = append(out, tools[i].Name)
	}
	return out
}

func TestRank(t *testing.T) {
	general := []extensions.ToolInfo{
		info("mcp__github__list_issues", "List issues in a repository. state open or closed"),
		info("mcp__github__create_pull_request", "Open a pull request."),
		info("mcp__linear__search_issues", "Search Linear issues by text."),
		info("mcp__docs__search", "Search the documentation."),
		info("localized", "搜索仓库问题"),
	}
	threads := []extensions.ToolInfo{
		info("mcp__app__queue_read", "Read a queued message of this thread."),
		info("mcp__dev-app__thread_read", "Read durable state and a paginated timeline from any thread. The default view returns user messages, assistant messages and plans."),
	}
	peekaboo := []extensions.ToolInfo{
		info("mcp__peekaboo__app", "Launch, quit, focus, or switch applications by name or bundle identifier."),
		info("mcp__peekaboo__see", "Capture the app window and describe the UI elements of the app."),
		info("mcp__peekaboo__window", "Move, resize, or close a window of an app."),
		info("mcp__peekaboo__image", "Take a screenshot of the screen, an app, or a window."),
	}
	for _, c := range []struct {
		name  string
		query string
		limit int
		tools []extensions.ToolInfo
		want  []string
	}{
		{"by relevance", "issue", 8, general, []string{"mcp__linear__search_issues", "mcp__github__list_issues"}},
		{"within the limit", "search", 1, general, []string{"mcp__docs__search"}},
		{"by the description alone", "closed", 8, general, []string{"mcp__github__list_issues"}},
		{"words without spaces", "问题", 8, general, []string{"localized"}},
		{"nothing matches", "kubernetes", 8, general, nil},
		{"only stop words", "the", 8, general, nil},
		{"the exact name after its server", "thread_read", 1, threads, []string{"mcp__dev-app__thread_read"}},
		{"the exact full name", "MCP__dev-app__Thread_Read", 1, threads, []string{"mcp__dev-app__thread_read"}},
		{"the whole name among other words", "read thread_read state", 1, threads, []string{"mcp__dev-app__thread_read"}},
		{"more words before a better word", "screenshot window", 1, peekaboo, []string{"mcp__peekaboo__image"}},
		{"an exact name before more words", "window", 1, peekaboo, []string{"mcp__peekaboo__window"}},
		{"a name before mentions", "deploy", 1, []extensions.ToolInfo{
			info("status", "Deploy status: last deploy, deploy log, deploy errors."),
			info("deploy_release", "Start a release of the current branch to an environment, run the migrations, switch traffic over, and wait until the new version is live and healthy."),
		}, []string{"deploy_release"}},
	} {
		if got := ranked(c.query, c.limit, c.tools...); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestRankReadsParameters(t *testing.T) {
	a, z := info("a", "Changes things."), info("z", "Changes things.")
	z.Parameters = map[string]any{"properties": map[string]any{"rows": map[string]any{"type": "array", "items": map[string]any{
		"anyOf": []any{map[string]any{"properties": map[string]any{"font": map[string]any{"description": "the typeface"}}}}}}}}
	for _, query := range []string{"row", "font", "typeface"} {
		if got := ranked(query, 8, a, z); !slices.Equal(got, []string{"z"}) {
			t.Errorf("%s: %q", query, got)
		}
	}
}
