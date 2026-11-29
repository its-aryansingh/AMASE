package telemetry

// SemanticConventionsGenAIVersion pins open-telemetry/semantic-conventions-genai v0.1.0.
const SemanticConventionsGenAIVersion = "d0e74ba6c48bcc4ded473b1828a8212f06b23753"

// GenAI attribute names from docs/registry/attributes/gen-ai.md at the pinned revision.
const (
	attrOperation        = "gen_ai.operation.name"
	attrAgent            = "gen_ai.agent.name"
	attrModel            = "gen_ai.request.model"
	attrInputTokens      = "gen_ai.usage.input_tokens"
	attrOutputTokens     = "gen_ai.usage.output_tokens"
	attrCacheReadTokens  = "gen_ai.usage.cache_read.input_tokens"
	attrCacheWriteTokens = "gen_ai.usage.cache_write.input_tokens"
	attrToolName         = "gen_ai.tool.name"
	attrCallID           = "gen_ai.tool.call.id"
)

const (
	attrServiceName    = "service.name"
	attrServiceVersion = "service.version"
	attrTaskID         = "amase.task.id"
	attrTurn           = "amase.turn"
	attrStopReason     = "amase.stop_reason"
	attrCost           = "amase.cost_usd"
	attrVerdict        = "amase.policy.verdict"
	attrRules          = "amase.policy.rules"
	attrDecisionTime   = "amase.policy.decided_in_ns"
	attrFingerprint    = "amase.policy.fingerprint"
	attrGovernorKind   = "amase.governor.kind"
	attrGovernorSteps  = "amase.governor.steps"
	attrGovernorTokens = "amase.governor.tokens"
	attrGovernorMode   = "amase.governor.mode"
	attrAttritionKind  = "amase.attrition.kind"
	attrPinDigest      = "amase.pin.bundle_sha256"
	attrPinTokens      = "amase.pin.tokens_est"
	attrCheckpoint     = "amase.checkpoint.phase"
	attrCheckpointRef  = "amase.checkpoint.ref"
	attrCheckpointTree = "amase.checkpoint.tree"
	attrCheckpointSHA  = "amase.checkpoint.commit"
	attrPrompt         = "amase.turn.prompt"
	attrAssistantText  = "amase.turn.assistant_text"
	attrToolArguments  = "amase.tool.arguments"
	attrToolResult     = "amase.tool.result"
)

func isContentAttribute(key string) bool {
	switch key {
	case attrPrompt, attrAssistantText, attrToolArguments, attrToolResult:
		return true
	default:
		return false
	}
}

func stringAttr(key, val string) Attribute {
	return Attribute{key, Value{String: &val}}
}

func intAttr(key string, val int64) Attribute {
	return Attribute{key, Value{Int: &val}}
}

func doubleAttr(key string, val float64) Attribute {
	return Attribute{key, Value{Double: &val}}
}

func stringsAttr(key string, vals []string) Attribute {
	values := make([]Value, 0, len(vals))
	for _, val := range vals {
		values = append(values, Value{String: &val})
	}
	return Attribute{key, Value{Array: &ArrayValue{Values: values}}}
}
