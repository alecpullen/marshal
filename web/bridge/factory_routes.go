package bridge

import "fmt"

// factoryUnsettledEffectText is the sentence for an effect whose outcome is not
// settled. It restates, for this command, the text factory_controller.go's
// command gate already gives, naming the step and what the person may do.
func factoryUnsettledEffectText(e *FactoryEffect, verb string) string {
	return fmt.Sprintf("the %s step %s is %s, so its outcome is not settled; check the item again before you %s it", e.Kind, e.ID, e.Status, verb)
}
