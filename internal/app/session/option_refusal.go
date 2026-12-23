package session

// OptionRefusal is the session's refusal to set an external agent option: the
// session does not run on an external agent, or the agent does not offer that
// option or value. Message is the server-authored sentence naming what was
// refused, safe to show to the person as it stands.
type OptionRefusal struct{ Message string }

func (r *OptionRefusal) Error() string { return r.Message }
