package core

import (
	"slices"
	"strings"
)

// Models are the aliases of `claude --model` that a job may ask for. The name
// becomes a process argument, so nothing else is accepted.
var Models = []string{"opus", "sonnet", "haiku", "fable"}

// CheckModel accepts "", the default, and the aliases in Models.
func CheckModel(model string) error {
	if model == "" || slices.Contains(Models, model) {
		return nil
	}
	return E("bad_model", "model", model, "valid", strings.Join(Models, ", "))
}
