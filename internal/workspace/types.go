package workspace

import (
	"context"
	"strings"
)

// Workspace is a temporary directory with a unique name.
type Workspace struct {
	// Dir is the path of the directory.
	Dir string
	// Exec runs commands in the directory.
	Exec Exec

	// vars replaces the {name} and {workspace} placeholders.
	vars *strings.Replacer
}

// Exec runs a command with stdin as its standard input and returns its standard output.
// Optional KEY=value entries override inherited variables for this process only.
type Exec func(ctx context.Context, command []string, stdin string, env ...string) (string, error)
