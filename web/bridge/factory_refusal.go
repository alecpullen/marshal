package bridge

import (
	"errors"
	"fmt"
)

// factoryRefusal is one create, update or submit refusal that says why.
//
// A refusal is a sentence the bridge composed about a request it declined:
// the field at fault, as a JSON path into that request, and the reason in the
// bridge's own words. The reason never carries text the bridge did not write
// itself — a path, a remote's output or a credential name is what the caller
// must not learn from an error, so an underlying error rides cause instead:
// it is logged where the refusal is raised and unwrapped where a caller asks,
// and it is never part of Error().
//
// sentinel is errFactoryConfig or errFactoryInput, so every existing
// errors.Is check and every log line that named one keeps working.
type factoryRefusal struct {
	sentinel error
	Field    string
	Reason   string
	cause    error
}

// Error reads "<sentinel>: <reason>", which is what the sentinel alone said
// plus the reason the refusal adds, so a caller reading the text sees the
// same classification it saw before the reason existed.
func (r *factoryRefusal) Error() string {
	if r == nil || r.sentinel == nil {
		return ""
	}
	if r.Reason == "" {
		return r.sentinel.Error()
	}
	return r.sentinel.Error() + ": " + r.Reason
}

// Unwrap answers the sentinel and, when there is one, the cause. Both are
// listed by value and never by text, so errors.Is finds either and nothing a
// client reads gains the cause's words.
func (r *factoryRefusal) Unwrap() []error {
	if r == nil || r.sentinel == nil {
		return nil
	}
	if r.cause != nil {
		return []error{r.sentinel, r.cause}
	}
	return []error{r.sentinel}
}

// factoryConfigRefusal is a configuration or capability refusal: the request
// is well formed and this bridge cannot act on it. cause is the underlying
// error, kept for the log and for errors.Is, or nil when there is none.
func factoryConfigRefusal(field, reason string, cause error) error {
	return &factoryRefusal{sentinel: errFactoryConfig, Field: field, Reason: reason, cause: cause}
}

// factoryInputRefusal is a refused request: a required value is missing, an
// import is too large, or a field states something the bridge cannot accept.
func factoryInputRefusal(field, reason string) error {
	return &factoryRefusal{sentinel: errFactoryInput, Field: field, Reason: reason}
}

// factoryRefusalIn rewrites a refusal's field to prefix + "." + Field, so a
// refusal raised against one plan of a submission names that plan's position
// in the call: "plan" becomes "plans[2].plan".
//
// An error that is not a refusal is returned untouched, and a field that is
// empty becomes the prefix itself, because there is nothing to append it to.
func factoryRefusalIn(err error, prefix string) error {
	refusal, ok := factoryRefusalOf(err)
	if !ok {
		return err
	}
	copied := *refusal
	if copied.Field == "" {
		copied.Field = prefix
	} else {
		copied.Field = prefix + "." + copied.Field
	}
	return &copied
}

// factoryRefusalFielded answers err with its field replaced, for the one place
// a caller knows better than the site that raised it which layer a value came
// from. An error that is not a refusal is returned untouched.
func factoryRefusalFielded(err error, field string) error {
	refusal, ok := factoryRefusalOf(err)
	if !ok {
		return err
	}
	copied := *refusal
	copied.Field = field
	return &copied
}

// factoryRefusalOf answers the refusal err carries, if any. A caller that only
// has the error — a transport writing a body, a tool writing a failure — asks
// this rather than formatting err.Error(), which is how a reason reaches a
// client without the cause's text travelling with it.
func factoryRefusalOf(err error) (*factoryRefusal, bool) {
	var refusal *factoryRefusal
	if errors.As(err, &refusal) && refusal != nil {
		return refusal, true
	}
	return nil, false
}

// factoryInputError answers err as an input refusal: one that already carries
// its own field and reason is passed through, and anything else keeps the
// wrapping every normalisation site has always produced.
//
// Normalisation's messages are bridge-composed, so the wrapper is not a leak;
// a refusal is passed through because nesting it would say "invalid factory
// input: invalid factory input: …", and because the field it carries is
// exactly what the wrapping would lose.
func factoryInputError(err error) error {
	if _, ok := factoryRefusalOf(err); ok {
		return err
	}
	return fmt.Errorf("%w: %v", errFactoryInput, err)
}
