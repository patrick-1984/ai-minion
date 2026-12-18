package ops

// UsageTokenSummary adds the latest stored input and output token counters
// across sessions last reported running in the requested Usage scope. A total
// covers only the sessions that reported that direction. Null means no report
// or an overflow, distinguished by the coverage count and overflow flag.
type UsageTokenSummary struct {
	Sessions         int    `json:"sessions"`
	InputSessions    int    `json:"input_sessions"`
	OutputSessions   int    `json:"output_sessions"`
	InputTokens      *int64 `json:"input_tokens"`  // tokens
	OutputTokens     *int64 `json:"output_tokens"` // tokens
	InputOverflow    bool   `json:"input_overflow,omitempty"`
	OutputOverflow   bool   `json:"output_overflow,omitempty"`
	ObservedAt       int64  `json:"observed_at"`                  // newest contributing session sample in Unix milliseconds, or zero
	OldestObservedAt int64  `json:"oldest_observed_at,omitempty"` // oldest contributing session sample in Unix milliseconds
}
