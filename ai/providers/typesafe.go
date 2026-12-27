package providers

import (
	"time"

	"github.com/zero-agentic/harness/ai"
)

// TypeSafe is the id of TypeSafe, whose models choose (ai.Models.Choose).
const TypeSafe = "typesafe"

var typesafe = Service{
	ID: TypeSafe, Name: "TypeSafe", API: ai.APISystemOne, BaseURL: "https://api.typesafe.ai/v1",
	suggest: []string{"jev-1.16.0"},
	models:  typesafeModels,
}

// jevFullPrice is when the half price of Jev 1.16's first weeks ends.
var jevFullPrice = time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
