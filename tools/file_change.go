package tools

import (
	"errors"
	"io/fs"
)

// FileChange is a change write or edit is about to make to a file.
type FileChange struct {
	ToolCallID string
	// Path is the file's, absolute.
	Path string
	// Before is what the file holds, when it Exists.
	Before []byte
	Exists bool
	After  []byte
}

// readBefore is the change of the file at path to after, with what read says
// it holds now.
func readBefore(read func(path string) ([]byte, error), callID, path string, after []byte) (FileChange, error) {
	before, err := read(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return FileChange{}, err
	}
	return FileChange{ToolCallID: callID, Path: path, Before: before, Exists: err == nil, After: after}, nil
}
