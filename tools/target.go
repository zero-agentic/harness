package tools

// Target is the file or folder a call of a file tool is about.
type Target struct {
	// Path is absolute, every link resolved (RealPath).
	Path string
	// Writes says that the call changes the file.
	Writes bool
}

// TargetOf is the target of a call of the tool name with params, as the tool
// finds it from the folder cwd; false when name is none of the file tools.
func TargetOf(name string, params map[string]any, cwd string) (Target, bool, error) {
	path, _ := stringParam(params, "path")
	resolve := ResolveToCwd
	switch name {
	case "read":
		resolve = ResolveReadPath
	case "write", "edit":
	case "grep", "find", "ls":
		if path == "" {
			path = "."
		}
	default:
		return Target{}, false, nil
	}
	absolutePath, err := resolve(path, cwd)
	if err != nil {
		return Target{}, true, err
	}
	return Target{Path: RealPath(absolutePath), Writes: name == "write" || name == "edit"}, true, nil
}
