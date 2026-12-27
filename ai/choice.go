package ai

import "context"

// Choice asks a model which one of Options fits State.
type Choice struct {
	// State is what the model judges: a text, or a value whose JSON names
	// the parts of it.
	State any
	// Instructions are the question.
	Instructions string
	// Options are the answers, in the order the model reads them.
	Options []ChoiceOption
}

// ChoiceOption is an answer a model may choose. The model reads both of its
// fields; an empty Description leaves it the Name alone.
type ChoiceOption struct{ Name, Description string }

// Chosen is a model's answer to a Choice.
type Chosen struct {
	// Name is the option's.
	Name string
	// Confidence is how sure the model is of it, from 0 to 1.
	Confidence float64
	// Probabilities are those of every option, by name.
	Probabilities map[string]float64
	// ResponseModel is the model that answered, as the service names it.
	ResponseModel string
	Usage         Usage
}

// ProviderChoices is the implementation of an API whose models choose.
type ProviderChoices interface {
	Choose(ctx context.Context, m Model, c Choice, o Options) (Chosen, error)
}

// Choose asks the model m, through its provider, to answer c. The API key
// is in no error.
func (ms *Models) Choose(ctx context.Context, m Model, c Choice, o Options) (Chosen, error) {
	p, ok := ms.GetProvider(m.Provider)
	if !ok {
		return Chosen{}, noProvider(m)
	}
	if p.choices == nil {
		return Chosen{}, &APIError{Kind: ErrRejected, Message: p.name + " makes no choices"}
	}
	chosen, err := p.choices.Choose(ctx, m, c, o)
	if err != nil {
		return Chosen{}, Redact(err, o.APIKey)
	}
	return chosen, nil
}
