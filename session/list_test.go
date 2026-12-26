package session

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestListSince(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "transcripts")
	var made []string
	for i, created := range []time.Time{
		time.Date(2026, 9, 30, 23, 0, 0, 0, time.UTC), time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC),
	} {
		h := testHeader()
		h.Created, h.ID = created, fmt.Sprintf("s_%d", i)
		tr, err := Create(dir, h)
		if err != nil {
			t.Fatal(err)
		}
		tr.Close()
		made = append(made, tr.Path())
	}
	if _, err := Create(dir, Header{ID: "s_0", Created: time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)}); err == nil {
		t.Error("created a transcript over another")
	}
	// A broken file is named in the error and the rest is listed.
	os.WriteFile(filepath.Join(dir, "2026-11", "s_bad.jsonl"), []byte("{}\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "2026-11", "notes.txt"), []byte("x"), 0o600)
	infos, err := List(dir, time.Date(2026, 10, 15, 0, 0, 0, 0, time.UTC))
	if err == nil || !strings.Contains(err.Error(), "s_bad.jsonl") {
		t.Errorf("error %v", err)
	}
	var got []string
	for _, i := range infos {
		got = append(got, i.Path)
	}
	if !slices.Equal(got, []string{made[2], made[1]}) {
		t.Errorf("listed %v", got)
	}
	if infos, _ := List(dir, time.Time{}); len(infos) != 3 {
		t.Errorf("all: %d", len(infos))
	}
	if infos, err := List(filepath.Join(dir, "none"), time.Time{}); err != nil || infos != nil {
		t.Errorf("no folder: %v %v", infos, err)
	}
}
