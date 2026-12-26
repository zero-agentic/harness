package agent_test

import (
	"context"
	"fmt"
	"os"

	"github.com/zero-agentic/harness/agent"
	"github.com/zero-agentic/harness/ai"
	"github.com/zero-agentic/harness/ai/providers"
)

func Example() {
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
	if end := a.Run(context.Background(), agent.Message{Message: ai.UserText("What is the weather in Oslo?")}); end.Err != nil {
		fmt.Println(end.Err)
	}
}
