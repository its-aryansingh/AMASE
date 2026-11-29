package waste

// Signal is the first observed warning. Line is a one-based physical JSONL line.
type Signal struct {
	Kind string `json:"kind"`
	Line int    `json:"line"`
}

func firstSignal(results []*toolResult) *Signal {
	type pair struct{ request, result [32]byte }
	repeats := make(map[pair]int)
	var cycles editCycles
	errorRun := 0
	for _, result := range results {
		if result.isError {
			errorRun++
		} else {
			errorRun = 0
		}
		call := result.call
		key := pair{request: call.fingerprint, result: result.fingerprint}
		repeats[key]++
		switch {
		case errorRun >= 2:
			return &Signal{Kind: "tool_error", Line: result.line}
		case repeats[key] >= 3:
			return &Signal{Kind: "repeat_call", Line: result.line}
		case cycles.observe(result):
			return &Signal{Kind: "edit_thrash", Line: result.line}
		}
	}
	return nil
}

type editCycles struct {
	target      string
	editedAt    int
	ambiguous   bool
	lastFailure string
	count       int
}

func (c *editCycles) observe(result *toolResult) bool {
	call := result.call
	switch {
	case call.edit && !result.isError:
		if c.lastFailure != call.target {
			c.lastFailure, c.count = "", 0
		}
		c.ambiguous = c.ambiguous || call.target == "" || (c.target != "" && c.target != call.target)
		c.target, c.editedAt = call.target, result.line
	case call.read && !result.isError:
		if call.target != "" && (call.target == c.target || call.target == c.lastFailure) {
			*c = editCycles{ambiguous: c.ambiguous}
		}
	case call.test:
		// A compound test command with a file write obscures attribution.
		if result.test != testFailed || call.mutation || c.ambiguous || c.target == "" || call.line <= c.editedAt {
			*c = editCycles{}
			return false
		}
		c.lastFailure, c.count = c.target, c.count+1
		c.target, c.editedAt = "", 0
		return c.count >= 3
	case call.mutation && !call.edit:
		*c = editCycles{ambiguous: true}
	}
	return false
}

func terminationCut(t transcript) *int {
	lastMutationLine, lastMutationResult := 0, -1
	for _, call := range t.calls {
		if call.mayMutate() {
			lastMutationLine = max(lastMutationLine, call.line)
		}
	}
	for i, result := range t.results {
		if result.call.mayMutate() && result.line >= lastMutationLine {
			lastMutationLine, lastMutationResult = result.line, i
		}
	}
	for i, result := range t.results {
		if result.test == testPassed &&
			(result.line > lastMutationLine || (result.line == lastMutationLine && i >= lastMutationResult)) {
			return &result.line
		}
	}
	return nil
}

func (call *toolCall) mayMutate() bool {
	// A failed direct edit is reported as rejected. A failing Bash script
	// may still have executed some of its writes before it returned.
	return call.mutation && !(call.edit && call.result != nil && call.result.isError)
}
