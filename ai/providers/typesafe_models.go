package providers

import "github.com/zero-agentic/harness/ai"

// typesafeModels are TypeSafe's models. The window is that of one question
// with its state. Their answers are free. They read pictures only with an
// opt-in header, which a Choice does not send.
var typesafeModels = []ai.Model{
	{ID: "jev-1.16.0", Name: "Jev 1.16", Input: textOnly, ContextWindow: 32_000,
		Cost: &ai.ModelCost{
			ModelCostRates: ai.ModelCostRates{Input: 0.021},
			Next:           &ai.ModelCostChange{From: jevFullPrice, Cost: *rates(0.042, 0, 0, 0)},
		}},
}
