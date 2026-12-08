package llm

// Stage is what a provider says it is doing in a turn.
type Stage int

// The stages a provider can signal. StageNone is a sign of life only.
const (
	StageNone Stage = iota
	StageWaiting
	StageThinking
	StageWriting
	StagePreparingTool
)

// Activity is one progress signal of a turn, from any provider. It is only
// ever built from something the provider sent.
type Activity struct {
	Stage  Stage
	Tool   string // the tool being composed, with StagePreparingTool
	Tokens int    // the provider's estimate of reasoning tokens; 0 = none
}
