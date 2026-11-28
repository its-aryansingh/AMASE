package telemetry

import (
	"github.com/its-aryansingh/amase/internal/event"
	"github.com/its-aryansingh/amase/internal/store"
)

func turnEvent(c store.Committed) (SpanEvent, bool) {
	e := c.Env
	s := SpanEvent{Name: string(e.Type), Time: c.TS}
	switch e.Type {
	case event.GovernorSignal:
		var d event.GovernorSignalData
		if e.Decode(&d) != nil {
			return SpanEvent{}, false
		}
		s.Attributes = []Attribute{
			stringAttr(attrGovernorKind, d.Kind), stringAttr(attrGovernorMode, d.Mode),
			intAttr(attrGovernorSteps, int64(d.Steps)), intAttr(attrGovernorTokens, d.Tokens),
		}
	case event.AttritionDetected:
		var d event.AttritionDetectedData
		if e.Decode(&d) != nil {
			return SpanEvent{}, false
		}
		s.Attributes = []Attribute{stringAttr(attrCallID, d.CallID), stringAttr(attrAttritionKind, d.Kind)}
	case event.PinInjected:
		var d event.PinInjectedData
		if e.Decode(&d) != nil {
			return SpanEvent{}, false
		}
		s.Attributes = []Attribute{stringAttr(attrPinDigest, d.BundleSHA256), intAttr(attrPinTokens, int64(d.TokensEst))}
	case event.CheckpointSaved:
		var d event.CheckpointSavedData
		if e.Decode(&d) != nil {
			return SpanEvent{}, false
		}
		s.Attributes = []Attribute{
			stringAttr(attrCheckpoint, d.Phase), stringAttr(attrCheckpointRef, d.Ref),
			stringAttr(attrCheckpointSHA, d.Commit), stringAttr(attrCheckpointTree, d.Tree),
		}
	default:
		return SpanEvent{}, false
	}
	return s, true
}
