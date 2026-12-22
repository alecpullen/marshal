package contract

// FactoryPlanCheck is which names in an item's plan are on its target branch.
type FactoryPlanCheck struct {
	ItemID       string `json:"itemId"`
	TargetBranch string `json:"targetBranch"`
	Commit       string `json:"commit"`
	// Checked is how many distinct names were looked up.
	Checked int `json:"checked"`
	// Truncated is true when the plan names more than the check looks up.
	Truncated bool `json:"truncated,omitempty"`
	// Missing are the names not found, in the plan's order.
	Missing []FactoryPlanCheckName `json:"missing"`
}

// FactoryPlanCheckName is one name the target branch does not have.
type FactoryPlanCheckName struct {
	Kind    string `json:"kind"` // "path" or "symbol"
	Name    string `json:"name"`
	Line    int    `json:"line"`    // the plan's own line number, from 1
	Section string `json:"section"` // the nearest heading above it
}
