package api

import "testing"

func TestVertexURL(t *testing.T) {
	for _, tt := range [][3]string{
		{"p-1", "us-central1", "https://us-central1-aiplatform.googleapis.com/v1/projects/p-1/locations/us-central1"},
		{"p-1", "global", "https://aiplatform.googleapis.com/v1/projects/p-1/locations/global"},
		{"p-1", "", "https://aiplatform.googleapis.com/v1/projects/p-1/locations/global"},
		{"p-1", "eu", "https://aiplatform.eu.rep.googleapis.com/v1/projects/p-1/locations/eu"},
		{"", "us-central1", "https://aiplatform.googleapis.com/v1"},
	} {
		if got := VertexURL(tt[0], tt[1]); got != tt[2] {
			t.Errorf("%q in %q: %s", tt[0], tt[1], got)
		}
	}
}
