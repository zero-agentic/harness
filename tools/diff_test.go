package tools

import (
	"encoding/json"
	"os"
	"testing"
)

// testdata/jsdiff.json holds the patches of jsdiff 8.0.4.
func TestDiffMatchesJsdiff(t *testing.T) {
	data, err := os.ReadFile("testdata/jsdiff.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name, Old, New string
		Context        int
		Patch          string
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		if got := createTwoFilesPatch("f.txt", "f.txt", c.Old, c.New, c.Context); got != c.Patch {
			t.Errorf("%s:\n%s\nwant\n%s", c.Name, got, c.Patch)
		}
	}
}
