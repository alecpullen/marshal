package ocr

import "time"

// Limits are what one OCR run may spend. A zero field is the default.
type Limits struct {
	MaxTokens   int
	Concurrency int
	Timeout     time.Duration
}

const (
	// MinMaxTokens and MaxMaxTokens bound a run's token budget.
	MinMaxTokens = 50_000
	MaxMaxTokens = 40_000_000
	// MaxConcurrency bounds how many groups a run reads at once.
	MaxConcurrency = 8
	// MaxTimeout bounds how long a run may take. The bridge's shadow deadline
	// sits above it and the longest wait for the host slot.
	MaxTimeout = 60 * time.Minute
	// MaxLeaseWait is how long a run waits for the one before it (C1).
	MaxLeaseWait = 20 * time.Minute
	// MaxHostRuns is how many OCR runs one host does at once.
	MaxHostRuns = 2
)

// resolved fills each zero field with its default: 150000, 2 and MaxWallTime.
func (l Limits) resolved() Limits {
	out := l
	if out.MaxTokens == 0 {
		out.MaxTokens = grantMaxTokens
	}
	if out.Concurrency == 0 {
		out.Concurrency = grantConcurrency
	}
	if out.Timeout == 0 {
		out.Timeout = MaxWallTime
	}
	return out
}

// validate refuses a resolved value outside its bounds with CodeInvalidRequest.
func (l Limits) validate() error {
	if l.MaxTokens < MinMaxTokens || l.MaxTokens > MaxMaxTokens {
		return errorWith(CodeInvalidRequest)
	}
	if l.Concurrency < 1 || l.Concurrency > MaxConcurrency {
		return errorWith(CodeInvalidRequest)
	}
	if l.Timeout < time.Minute || l.Timeout > MaxTimeout {
		return errorWith(CodeInvalidRequest)
	}
	return nil
}
