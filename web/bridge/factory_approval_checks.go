package bridge

// factoryChecksSettled reports whether an approval's CI configuration is
// settled: the draft names the checks it expects, or acknowledges the
// repository requires none. It is the one rule every surface asks before it
// takes an approval (factory manager design D4).
func factoryChecksSettled(c FactoryConfig) bool {
	return len(c.ExpectedChecks) > 0 || c.NoRequiredCIAcknowledged
}

// factoryChecksRefusalText is the one wording an unsettled approval is
// refused with. It names the two fields a caller or a person can state,
// because stating one of them is the only way forward.
const factoryChecksRefusalText = "the approval states no expected CI checks: " +
	"set config.expectedChecks, or set config.noRequiredCIAcknowledged when the repository requires none"

// factoryChecksRefusal is the refusal an unsettled approval gets on every
// surface, in the one wording: a configuration refusal, so the one reason
// travels as the refusal's reason on every surface that reports one.
func factoryChecksRefusal() error {
	return factoryConfigRefusal("", factoryChecksRefusalText, nil)
}
