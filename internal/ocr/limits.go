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
	MaxMaxTokens = 10_000_000
	// MaxConcurrency bounds how many groups a run reads at once.
	MaxConcurrency = 8
	// MaxTimeout bounds how long a run may take. The bridge's shadow deadline
	// sits just above it.
	MaxTimeout = 30 * time.Minute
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
